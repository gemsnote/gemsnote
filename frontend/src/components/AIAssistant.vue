<script setup lang="ts">
import {computed,onBeforeUnmount,ref} from 'vue'
import {RouterLink} from 'vue-router'
import {objectId} from '../api'
import {captureAIClient,aiScopeKey,type AIRun,type AIRequest,type AISelection} from '../ai'
import AISelectionDialog from './AISelectionDialog.vue'
import {errorCode,errorMessage,ApiError} from '../errors'
import {language} from '../i18n'
import {confirmAction} from '../dialogs'

const props=defineProps<{noteId:string;available:boolean;transfers?:boolean;probe?:()=>Promise<void>;prepare:()=>Promise<{noteId:string;usn:number;localNoteId?:string}>;apply:(run:AIRun,request:AIRequest)=>Promise<AIRun>}>()
const client=captureAIClient(),request=client.request
type Profile={id:string;label:string;model:string;version:number;default:boolean;baseUrl:string}
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const richKindLabel=(kind:string)=>(({paragraph:tr('段落','Paragraph'),heading:tr('标题区块','Heading'),quote:tr('引用','Quote'),code:tr('代码','Code'),bulletList:tr('无序列表','Bullet list'),numberedList:tr('有序列表','Numbered list')} as Record<string,string>)[kind]||kind)
const expanded=ref(false),profiles=ref<Profile[]>([]),selected=ref(''),message=ref(''),includeContent=ref(true),busy=ref(false),problem=ref(''),live=ref(''),run=ref<AIRun>(),past=ref<AIRun[]>([])
const profilesLoaded=ref(false)
const handoffLength=computed(()=>Array.from(handoffText.value).length)
const handoffDraft=ref<any>(),handoffText=ref(''),sessionHandoff=ref<any>(),handoffTarget=ref<Profile>(),handoffRequest=ref(''),handoffAttemptText=ref('')
const switchingModel=computed(()=>!!session.value&&!!provider.value&&sessionProfile.value!==`${provider.value.id}:${provider.value.version}`&&sessionScope===aiScopeKey(scope.value))

const active=computed(()=>!!run.value&&['queued','running','awaiting_approval'].includes(run.value.status))
const provider=computed(()=>profiles.value.find(p=>p.id===selected.value))
const tool=ref(''),toolLabel=computed(()=>({get_current_note:tr('正在读取当前笔记…','Reading the current note…'),read_note:tr('正在读取授权笔记…','Reading an authorized note…'),search_notes:tr('正在搜索授权笔记…','Searching authorized notes…'),list_notebooks:tr('正在读取授权笔记本…','Listing authorized notebooks…'),propose_note_updates:tr('正在生成修改提案…','Preparing an edit proposal…'),propose_note_transfer:tr('正在生成复制或移动提案…','Preparing a copy or move proposal…')}[tool.value]||tr('正在处理…','Processing…')))
const books=ref<{id:string;title:string;parentId:string}[]>([]),bookCursor=ref(''),booksMore=ref(false),booksLoaded=ref(false),booksBusy=ref(false),scopeBooks=ref<string[]>([]),scopeBodies=ref(false),scopeTransfers=ref(false)
const sharedNotes=ref<{id:string;title:string;ownerId:string;ownerName:string}[]>([]),sharedCursor=ref(''),sharedMore=ref(false),sharedLoaded=ref(false),sharedBusy=ref(false),scopeShared=ref<string[]>([])
const scopeCount=computed(()=>scopeBooks.value.length+scopeShared.value.length)
const selection=ref<AISelection>(),selectionSource=ref<{content:string;usn:number;contentDigest:string;markdown:boolean}>()
const scope=computed(()=>({notebookIds:[...scopeBooks.value].sort(),...(scopeShared.value.length?{sharedNoteIds:[...scopeShared.value].sort()}:{}),includeContent:!!scopeCount.value&&scopeBodies.value,...(scopeBooks.value.length&&scopeTransfers.value&&props.transfers?{allowTransfers:true}:{}),...(selection.value?{selection:selection.value}:{})}))
async function selectPassage(){if(busy.value||active.value)return;busy.value=true;problem.value='';try{const source=await props.prepare();const result=await request(`/ai/current-note?noteId=${encodeURIComponent(source.noteId)}`);if(disposed)return;if(result.Note.noteId!==source.noteId||result.Note.usn!==source.usn)throw new ApiError('aiNoteChanged');selectionSource.value={content:result.Note.content,usn:result.Note.usn,contentDigest:result.contentDigest,markdown:result.Note.markdown}}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
function selectedPassage(value:AISelection|undefined){selectionSource.value=undefined;if(value){selection.value=value;includeContent.value=false}}
const transfer=computed(()=>run.value?.proposal?.transfer)
const readers=(items:{userId:string;username:string}[])=>items.length?tr('本人，以及：','You, plus: ')+items.map(u=>u.username||u.userId).join(', '):tr('仅本人','Only you')
let sessionScope=aiScopeKey()
async function loadBooks(){if(booksBusy.value||(booksLoaded.value&&!booksMore.value))return;booksBusy.value=true;try{const page=await request(`/ai/notebooks?cursor=${encodeURIComponent(bookCursor.value)}`);if(disposed)return;books.value.push(...page.Items.filter((n:any)=>!books.value.some(b=>b.id===n.id)));bookCursor.value=page.nextCursor||'';booksMore.value=!!page.hasMore;booksLoaded.value=true}catch(e){problem.value=errorMessage(e)}finally{booksBusy.value=false}}
async function loadShared(){if(sharedBusy.value||(sharedLoaded.value&&!sharedMore.value))return;sharedBusy.value=true;try{const page=await request(`/ai/shared-notes?cursor=${encodeURIComponent(sharedCursor.value)}`);if(disposed)return;sharedNotes.value.push(...page.Items.filter((n:any)=>!sharedNotes.value.some(v=>v.id===n.id)));sharedCursor.value=page.nextCursor||'';sharedMore.value=!!page.hasMore;sharedLoaded.value=true}catch(e){problem.value=errorMessage(e)}finally{sharedBusy.value=false}}
const session=ref(''),sessionProfile=ref('')
let disposed=false,subscription:AbortController|undefined
let startAttempt={fingerprint:'',id:''}
async function expand(){expanded.value=!expanded.value;if(!expanded.value)return;problem.value='';try{
 if(props.probe)await props.probe()
 profiles.value=(await request('/ai/profiles')).Profiles;profilesLoaded.value=true;if(!profiles.value.some(p=>p.id===selected.value))selected.value=(profiles.value.find(p=>p.default)||profiles.value[0])?.id||''
 if(!session.value){
  const sessions=(await request(`/ai/sessions?noteId=${encodeURIComponent(props.noteId)}`)).Sessions||[]
  const previous=sessions.find((s:any)=>s.activeRunId&&profiles.value.some(p=>p.id===s.profileId))||sessions.find((s:any)=>s.profileId===selected.value&&aiScopeKey(s.scope)===aiScopeKey(scope.value))
  if(previous){const history=(await request(`/ai/sessions/${previous.id}/runs`)).Runs||[];if(disposed)return;selected.value=previous.profileId;scopeBooks.value=[...(previous.scope?.notebookIds||[])];scopeShared.value=[...(previous.scope?.sharedNoteIds||[])];scopeBodies.value=!!previous.scope?.includeContent;scopeTransfers.value=!!previous.scope?.allowTransfers;selection.value=previous.scope?.selection;if(selection.value)includeContent.value=false;sessionHandoff.value=previous.handoff;if(previous.handoff?.includeContent)includeContent.value=true;session.value=previous.id;sessionScope=aiScopeKey(previous.scope);sessionProfile.value=`${previous.profileId}:${previous.profileVersion}`;past.value=history.slice(1).reverse();if(history[0]){update(history[0]);if(['queued','running'].includes(history[0].status))void follow(history[0].id)}}
 }
}catch(e){problem.value=errorMessage(e)}}
function update(value:AIRun){if(disposed)return;run.value=value;if(!['queued','running'].includes(value.status)){tool.value='';live.value=value.answer;if(value.status==='failed')problem.value=errorMessage(value.error)}}
async function follow(id:string){
 subscription?.abort();const controller=new AbortController();subscription=controller;let cursor='0-0',terminal=false
 while(!disposed&&!controller.signal.aborted&&!terminal){
  try{await client.subscribe(id,cursor,event=>{if(disposed)return;if(event.id)cursor=event.id
   if(event.type==='delta')live.value+=String(event.data.text||'')
   if(event.type==='tool')tool.value=event.data.status==='completed'?'':String(event.data.name||'')
   if(event.type==='snapshot')update(event.data)
   if(event.type==='end')terminal=true
   if(event.type==='error')throw new ApiError(event.data.code||'aiEventsUnavailable')
  },controller.signal)
  }catch(e){if(controller.signal.aborted||disposed)return
   if(errorCode(e)==='aiEventsExpired'){cursor='0-0';live.value=''}
   else if(['aiTaskNotFound','NOTLOGIN'].includes(errorCode(e))){problem.value=errorMessage(e);if(errorCode(e)==='aiTaskNotFound'){session.value='';sessionProfile.value='';past.value=[];run.value=undefined;live.value=''}return}
   else problem.value=tr('连接已中断，正在恢复任务状态…','Connection interrupted. Restoring task status…')
  }
  if(terminal||disposed)return
  try{const result=await request(`/ai/runs/${id}`,undefined,{signal:controller.signal});update(result.Run);terminal=!['queued','running'].includes(result.Run.status)}catch(e){if(!controller.signal.aborted)problem.value=errorMessage(e)}
  if(!terminal)await new Promise<void>(resolve=>{const timer=setTimeout(resolve,1000);controller.signal.addEventListener('abort',()=>{clearTimeout(timer);resolve()},{once:true})})
 }
}
async function send(){if(handoffDraft.value||busy.value||active.value||!message.value.trim()||!provider.value)return;busy.value=true;problem.value=''
 try{const source=await props.prepare();if(disposed||(source.localNoteId||source.noteId)!==props.noteId)return
  const profile=provider.value;if(!profile)return
  if(!session.value||sessionProfile.value!==`${profile.id}:${profile.version}`||sessionScope!==aiScopeKey(scope.value)){const result=await request('/ai/sessions',{noteId:source.noteId,profileId:profile.id,profileVersion:profile.version,scope:scope.value});sessionHandoff.value=undefined;session.value=result.Session.id;sessionProfile.value=`${profile.id}:${profile.version}`;sessionScope=aiScopeKey(scope.value);past.value=[];run.value=undefined;live.value=''}
  if(run.value)past.value.push(run.value)
  const fingerprint=JSON.stringify([session.value,message.value,source.usn,includeContent.value]);if(startAttempt.fingerprint!==fingerprint)startAttempt={fingerprint,id:objectId()}
  live.value='';const result=await request(`/ai/sessions/${session.value}/runs`,{requestId:startAttempt.id,message:message.value,usn:source.usn,includeContent:includeContent.value});if(disposed){await client.cancel(result.Run.id);return};startAttempt={fingerprint:'',id:''};update(result.Run);message.value='';void follow(result.Run.id)
 }catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
async function cancel(reject=false){if(!run.value||busy.value)return;busy.value=true;try{const result=await request(`/ai/runs/${run.value.id}/${reject?'reject':'cancel'}`,{});subscription?.abort();update(result.Run)}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
async function accept(){if(!run.value?.proposal||busy.value)return;busy.value=true;problem.value='';try{update(await props.apply(run.value,request))}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
async function clear(){if(!session.value||!await confirmAction(tr('清除此会话？活动任务会被取消。','Clear this conversation? Active tasks will be cancelled.')))return;busy.value=true;try{await request(`/ai/sessions/${session.value}`,{},{method:'DELETE'});subscription?.abort();session.value='';sessionProfile.value='';sessionHandoff.value=undefined;past.value=[];run.value=undefined;live.value=''}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
async function openHandoff(){if(busy.value||active.value||run.value?.proposalStatus==='pending'||!switchingModel.value)return;busy.value=true;problem.value='';try{
 const target=provider.value;if(!target)return
 const result=await request(`/ai/sessions/${session.value}/handoff`);if(disposed)return
 handoffTarget.value={...target};handoffDraft.value=result.Handoff;handoffText.value=result.Handoff.previousSummary||'';handoffRequest.value=objectId();handoffAttemptText.value=handoffText.value
}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
async function confirmHandoff(){const draft=handoffDraft.value,target=handoffTarget.value;if(busy.value||!draft||!target||!handoffText.value.trim()||handoffLength.value>8000)return;busy.value=true;problem.value='';try{
 if(handoffAttemptText.value!==handoffText.value){handoffRequest.value=objectId();handoffAttemptText.value=handoffText.value}
 const result=await request('/ai/sessions',{noteId:draft.noteId,profileId:target.id,profileVersion:target.version,scope:draft.scope,handoff:{sourceSessionId:draft.sourceSessionId,digest:draft.digest,text:handoffText.value,requestId:handoffRequest.value}});if(disposed)return
 subscription?.abort();session.value=result.Session.id;sessionProfile.value=`${target.id}:${target.version}`;sessionScope=aiScopeKey(draft.scope);sessionHandoff.value=result.Session.handoff;selected.value=target.id;if(result.Session.handoff?.includeContent)includeContent.value=true;past.value=[];run.value=undefined;live.value='';handoffDraft.value=undefined
}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
onBeforeUnmount(()=>{disposed=true;subscription?.abort();client.close();if(run.value&&active.value)void client.cancel(run.value.id).catch(()=>{})})
</script>

<template>
 <aside class="ai-assistant" :class="{expanded}">
  <button v-if="!expanded" class="ai-toggle" @click="expand" :aria-label="tr('AI 助手','AI assistant')">AI</button>
  <section v-else role="region" :aria-label="tr('AI 助手','AI assistant')">
   <header><strong>{{tr('AI 助手','AI assistant')}}</strong><select v-model="selected" :disabled="busy||active" :aria-label="tr('模型','Model')"><option v-for="p in profiles" :key="p.id" :value="p.id">{{p.label}} · {{p.model}}</option></select><button :disabled="busy" @click="clear">{{tr('清空','Clear')}}</button><button @click="expanded=false">{{tr('收起','Collapse')}}</button></header>
   <p v-if="switchingModel">{{tr('发送会开始空白会话，也可以确认摘要后接续。','Sending starts a clean conversation. You can continue with a reviewed summary instead.')}} <button :disabled="busy||active||run?.proposalStatus==='pending'" @click="openHandoff">{{tr('用摘要接续','Continue with summary')}}</button></p>
   <details v-if="sessionHandoff"><summary>{{tr('已接续确认的摘要','Confirmed summary carried over')}}</summary><pre>{{sessionHandoff.text}}</pre></details>
   <p v-if="profilesLoaded&&!profiles.length"><RouterLink to="/user/account">{{tr('前往账号配置 AI 模型','Configure an AI model in your account')}}</RouterLink></p>
   <div class="ai-messages" aria-live="polite">
    <p v-if="!profiles.length">{{tr('请先到账户页配置模型。','Configure a model on the account page first.')}} <a href="/user/account">{{tr('账户','Account')}}</a></p>
    <template v-for="item in past" :key="item.id"><p class="ai-user">{{item.message}}</p><pre>{{item.answer}}</pre></template>
    <p v-if="run" class="ai-user">{{run.message}}</p><pre v-if="live" tabindex="0" :aria-label="tr('AI 回答','AI response')">{{live}}</pre>
    <p v-if="run&&['queued','running'].includes(run.status)" role="status">{{run.status==='queued'?tr('等待执行…','Queued…'):tr('正在生成…','Generating…')}}</p>
    <p v-if="tool" role="status">{{toolLabel}}</p>
    <div v-if="run?.proposal&&run.status==='awaiting_approval'" class="ai-proposal">
     <template v-if="transfer">
      <strong>{{transfer.operation==='copy'?tr('待确认的复制','Copy awaiting approval'):tr('待确认的移动','Move awaiting approval')}}</strong>
      <p>{{tr('来源：','Source: ')}}{{transfer.source.title}} · {{transfer.sourceNotebook?.title||tr('未归类','Unfiled')}}</p>
      <p>{{tr('目标笔记本：','Target notebook: ')}}{{transfer.targetNotebook.title}}</p>
      <p>{{tr('格式：','Format: ')}}{{transfer.source.markdown?'MD':'RT'}} · {{tr('附件：','Attachments: ')}}{{transfer.attachments.length}} · {{(transfer.totalBytes/1024/1024).toFixed(2)}} MiB</p>
      <p>{{tr('操作前可读取来源笔记：','Can read the source before: ')}}{{readers(transfer.access.before)}}</p>
      <p class="ai-access">{{tr('操作后可读取结果笔记：','Can read the result after: ')}}{{readers(transfer.access.after)}}</p>
      <small>{{transfer.operation==='copy'?tr('创建独立副本，保留正文、格式、标签和星标。目标笔记本的共享适用于副本。','Create an independent copy preserving content, format, tags and star. The target notebook’s sharing applies to the copy.'):tr('移动后保留笔记的直接共享，目标笔记本的共享也会生效。','Direct note sharing is kept after moving; the target notebook’s sharing also applies.')}}</small>
      <details v-if="transfer.attachments.length"><summary>{{tr('附件清单','Attachment list')}}</summary><ul><li v-for="file in transfer.attachments" :key="file.id">{{file.title}} · {{file.size}} B</li></ul></details>
     </template>
     <template v-else><strong>{{tr('待确认的修改','Changes awaiting approval')}}</strong>
      <template v-for="field in (['title','content','tags'] as const)" :key="field"><details v-if="JSON.stringify(run.snapshot[field])!==JSON.stringify(run.proposal[field])" open><summary>{{field==='title'?tr('标题','Title'):field==='content'?tr('正文','Content'):tr('标签','Tags')}}</summary><div v-if="field==='content'&&run.proposal.richTextChanges?.length" class="ai-rich-changes"><article v-for="(change,index) in run.proposal.richTextChanges" :key="index"><strong>{{change.operation==='replaceText'?tr('替换文本','Replace text'):tr('追加区块','Append block')}}</strong><small v-if="change.kind">{{richKindLabel(change.kind)}}</small><div class="ai-diff"><pre class="before">{{change.before}}</pre><pre class="after">{{change.after}}</pre></div></article><small>{{tr('仅修改确认的文本和追加区块，保留其余 HTML 结构与资源。','Only the reviewed text and appended blocks change; other HTML structure and resources are preserved.')}}</small></div><div v-else class="ai-diff"><pre class="before">{{Array.isArray(run.snapshot[field])?(run.snapshot[field] as string[]).join(', '):run.snapshot[field]}}</pre><pre class="after">{{Array.isArray(run.proposal[field])?(run.proposal[field] as string[]).join(', '):run.proposal[field]}}</pre></div></details></template>
     </template>
     <button :disabled="busy" @click="accept">{{transfer?(transfer.operation==='copy'?tr('确认复制','Confirm copy'):tr('确认移动','Confirm move')):tr('接受并保存','Accept and save')}}</button><button :disabled="busy" @click="cancel(true)">{{tr('拒绝','Reject')}}</button>
    </div>
    <p v-if="run?.proposalStatus==='approved'" class="ai-success">{{tr('已保存至服务端','Saved to server')}}</p>
    <p v-if="problem" role="alert" class="ai-error">{{problem}}</p>
   </div>
   <form @submit.prevent="send"><p v-if="!available" class="ai-error">{{tr('AI 当前不可用，请检查网络或联系管理员。','AI is unavailable. Check your connection or contact the administrator.')}}</p><label><input v-model="includeContent" type="checkbox" :disabled="busy||active||!!selection||(!!sessionHandoff?.includeContent&&!switchingModel&&sessionScope===aiScopeKey(scope))">{{tr('包含当前笔记正文','Include current note content')}}</label>
    <div class="ai-selection-controls"><button type="button" :disabled="busy||active||!available" @click="selectPassage">{{tr('选择正文片段','Select a source passage')}}</button><template v-if="selection"><small>{{selection.mode==='replace'?tr('仅替换选区','Replace selection only'):tr('选区仅作参考','Selection as read-only reference')}} · {{selection.end-selection.start}} {{tr('个字符','characters')}}</small><button type="button" :disabled="busy||active" @click="selection=undefined">{{tr('移除选区','Remove selection')}}</button></template></div>
    <details class="ai-scope" @toggle="(event:Event)=>{if((event.target as HTMLDetailsElement).open){void loadBooks();void loadShared()}}"><summary>{{tr('其他笔记本授权范围','Other authorized notebooks')}} ({{scopeCount}}/10) <span v-if="scopeCount">· {{scopeBodies?tr('含正文','Content allowed'):tr('仅元数据','Metadata only')}}<template v-if="scopeShared.length"> · {{tr('共享只读','Shared read-only')}} {{scopeShared.length}}</template></span></summary><small>{{tr('仅参考所选本人笔记本和逐篇勾选的共享笔记，不包含子笔记本或未上传内容。共享笔记只读。更改范围将创建新会话。','Use only selected owned notebooks and individually selected shared notes, excluding descendants and unuploaded changes. Shared notes are read-only. Changing scope starts a new conversation.')}}</small><div class="ai-scope-books"><label v-for="book in books" :key="book.id"><input v-model="scopeBooks" :value="book.id" type="checkbox" :disabled="busy||active||(!scopeBooks.includes(book.id)&&scopeCount>=10)">{{book.title}}</label></div><button v-if="booksMore" type="button" :disabled="booksBusy" @click="loadBooks">{{tr('加载更多','Load more')}}</button><small>{{tr('共享给我的笔记（逐篇授权，只读）','Notes shared with me (authorize individually, read-only)')}}</small><div class="ai-scope-books"><label v-for="note in sharedNotes" :key="note.id"><input v-model="scopeShared" :value="note.id" type="checkbox" :disabled="busy||active||(!scopeShared.includes(note.id)&&scopeCount>=10)">{{note.title}} · {{note.ownerName}}</label></div><button v-if="sharedMore" type="button" :disabled="sharedBusy" @click="loadShared">{{tr('加载更多共享笔记','Load more shared notes')}}</button><label><input v-model="scopeBodies" type="checkbox" :disabled="busy||active||!scopeCount">{{tr('允许发送所选笔记本和共享笔记的正文','Allow sending content from selected notebooks and shared notes')}}</label><label v-if="transfers"><input v-model="scopeTransfers" type="checkbox" :disabled="busy||active||!scopeBooks.length">{{tr('允许提出复制或移动提案（仍需逐次确认）','Allow copy or move proposals (each still requires confirmation)')}}</label></details>
    <small v-if="provider">{{tr('发送至：','Send to: ')}}{{provider.baseUrl}}</small><textarea v-model="message" :disabled="busy||active||!available" maxlength="32000" :aria-label="tr('给 AI 的消息','Message to AI')" @keydown.ctrl.enter.prevent="send"/><div><button :disabled="busy||active||!available||!selected||!message.trim()">{{tr('发送','Send')}}</button><button v-if="run&&['queued','running'].includes(run.status)" type="button" :disabled="busy" @click="cancel()">{{tr('停止','Stop')}}</button></div></form>
  </section>
  <Teleport to="body"><div v-if="handoffDraft" class="ai-handoff-overlay"><form class="ai-handoff" role="dialog" aria-modal="true" :aria-label="tr('确认摘要接续','Confirm summary handoff')" @submit.prevent="confirmHandoff">
   <h3>{{tr('确认摘要接续','Confirm summary handoff')}}</h3><p>{{handoffTarget?.label}} · {{handoffTarget?.model}}</p>
   <p>{{tr('参考原会话，编辑要交给新模型的摘要。确认只创建会话，不自动调用模型；授权范围和引用版本保持不变。','Review the original conversation and write the summary for the new model. Confirmation creates a conversation without calling a model. Scope and source versions stay pinned.')}}</p>
   <details><summary>{{tr('参考原会话','Review original conversation')}}</summary><pre v-if="handoffDraft.previousSummary">{{handoffDraft.previousSummary}}</pre><p v-for="(item,index) in handoffDraft.messages" :key="index"><strong>{{item.role==='user'?tr('我','Me'):tr('助手','Assistant')}}</strong><br>{{item.content}}</p></details>
   <p v-if="handoffDraft.includeContent">{{tr('摘要来源包含当前笔记正文，接续后需保留此正文授权。','The source includes current-note content. Keep that content authorized when continuing.')}}</p>
   <label>{{tr('接续摘要','Handoff summary')}}<textarea v-model="handoffText" :aria-label="tr('接续摘要','Handoff summary')" maxlength="16000" :disabled="busy" /></label><small>{{handoffLength}} / 8000</small>
   <p v-if="problem" class="ai-error" role="alert">{{problem}}</p>
   <footer><button type="button" :disabled="busy" @click="handoffDraft=undefined">{{tr('取消','Cancel')}}</button><button type="submit" :disabled="busy||!handoffText.trim()||handoffLength>8000">{{tr('确认并创建会话','Confirm and create conversation')}}</button></footer>
  </form></div></Teleport>
 </aside>
 <Teleport to="body"><AISelectionDialog v-if="selectionSource" v-bind="selectionSource" @done="selectedPassage"/></Teleport>
</template>

<style scoped>
.ai-scope{font-size:.85rem;margin:.4rem 0}.ai-scope-books{display:flex;flex-direction:column;max-height:8rem;overflow:auto}.ai-scope-books label{display:flex!important}
.ai-assistant{position:absolute;right:1rem;bottom:3rem;z-index:20}.ai-toggle{width:48px;height:48px;border-radius:50%;background:#193b35;color:white}.ai-assistant.expanded{left:0;right:0;bottom:0;background:#fff;border:1px solid #b7c7c0;box-shadow:0 -4px 20px #0002}.ai-assistant>section{display:flex;flex-direction:column;height:60vh;min-height:360px;max-height:85vh;resize:vertical;overflow:auto}.ai-assistant header{display:flex;flex-shrink:0;gap:.4rem;align-items:center;padding:.5rem;background:#193b35;color:white}.ai-assistant header select{flex:1;min-width:0;color:#193b35;background:#fff}.ai-assistant header button{color:#193b35;background:#fff}.ai-messages{flex:1;min-height:8rem;overflow:auto;padding:.75rem}.ai-user{background:#e9eee8;padding:.5rem;border-radius:.5rem}.ai-assistant pre{white-space:pre-wrap;overflow-wrap:anywhere;font:inherit;margin:.4rem 0}.ai-proposal{border:1px solid #b7c7c0;padding:.5rem}.ai-diff{display:grid;grid-template-columns:1fr 1fr;gap:.5rem}.before{background:#fceeed}.after{background:#e9f4ec}.ai-assistant form{flex:0 1 auto;max-height:45%;overflow:auto;padding:.5rem;border-top:1px solid #ddd}.ai-assistant form label{display:inline-flex;gap:.4rem;align-items:center}.ai-assistant input[type=checkbox]{width:auto}.ai-assistant small{display:block;overflow-wrap:anywhere}.ai-assistant textarea{width:100%;height:3rem;resize:vertical;box-sizing:border-box}.ai-error{color:#b42318}.ai-success{color:#193b35}@media(max-width:700px){.ai-assistant.expanded{position:fixed;bottom:0;left:0;right:0;padding-bottom:env(safe-area-inset-bottom)}.ai-assistant>section{height:60dvh}.ai-diff{grid-template-columns:1fr}}
.ai-handoff-overlay{position:fixed;inset:0;background:#0006;z-index:2100;display:grid;place-items:center;padding:1rem}.ai-handoff{background:white;color:#193b35;padding:1rem;border-radius:.6rem;max-width:42rem;width:100%;max-height:85dvh;overflow:auto;box-sizing:border-box}.ai-handoff textarea{width:100%;height:10rem;box-sizing:border-box}.ai-handoff pre,.ai-handoff p{white-space:pre-wrap;overflow-wrap:anywhere}.ai-handoff footer{display:flex;gap:.6rem;justify-content:flex-end;margin-top:.7rem}
</style>
