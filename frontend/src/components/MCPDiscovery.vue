<script setup lang="ts">
import {computed,onBeforeUnmount,onMounted,ref,watch,shallowRef} from 'vue'
import {DialogContent,DialogOverlay,DialogPortal,DialogRoot,DialogTitle} from 'reka-ui'
import {captureAIClient} from '../ai'
import {formatDate,language} from '../i18n'
import {errorCode,errorMessage} from '../errors'
import {discoverMCPServices,type DiscoveryRound,type Access,type AuthFilter,type MCPRecommendation,type Preview,type Search,type Candidate} from '../mcpDiscovery'

const props=defineProps<{open?:boolean;active?:boolean}>()
const emit=defineEmits<{close:[];selected:[value:MCPRecommendation]}>()
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const client=captureAIClient()
const life=new AbortController()
let run:AbortController|undefined
const step=ref(1),description=ref(''),loading=ref(true),busy=ref(false),problem=ref(''),status=ref('')
const scope=ref<AuthFilter>('smart')
const profile=ref<{id:string;version:number;label:string;model:string}>()
const suggestions=ref<MCPRecommendation[]>([]),selected=ref(''),expanded=ref('')
type ResultFilter='all'|'anonymous'|'key'|'oauth'
const filter=ref<ResultFilter>('all')
const address=ref<Record<string,string>>({})
const authInfo=ref<Record<string,{auth:string;header:string;freeEvidence:string;capabilityNotes:string;credentialUrl:string}>>({})
const review=shallowRef<Search>()
const round=shallowRef<DiscoveryRound>()
const canSearchWeb=computed(()=>round.value?.webEnabled&&!round.value.quotaLimited&&(!round.value.webStatus||['failed','busy','unavailable'].includes(round.value.webStatus)))
const pending=computed(()=>review.value?.pending??[])
const hasAddress=computed(()=>pending.value.some(item=>address.value[item.suggestionId]?.trim()))
const submitting=ref(false)
const confirmed=ref<Record<string,Candidate>>({})
const failures=ref<Record<string,string>>({})
let completeReview:((rows:Candidate[])=>void)|undefined

function reviewAddresses(search:Search,signal:AbortSignal){
 signal.throwIfAborted()
 review.value=search
 step.value=2
 status.value=''
 address.value=Object.fromEntries(search.pending.map(item=>[item.suggestionId,item.endpoint||'']))
 authInfo.value=Object.fromEntries(search.pending.map(item=>[item.suggestionId,{auth:"",header:"",freeEvidence:"",capabilityNotes:"",credentialUrl:""}]))
 failures.value={}
 confirmed.value={}
 return new Promise<Candidate[]>(resolve=>{completeReview=resolve})
}

async function continueReview(skip:boolean){
 const search=review.value
 const signal=run?.signal
 if(!search||!signal||submitting.value||!completeReview)return
 submitting.value=true
 failures.value={}
 const rows=confirmed.value
 try{
  if(!skip){
   for(const item of search.pending){
    const id=item.suggestionId
    const endpoint=address.value[id]?.trim()
    if(!endpoint||rows[id])continue
    status.value=tr(`正在确认 ${item.name}…`,`Checking ${item.name}…`)
    try{
     const result=await client.request('/admin/mcp/discovery/confirm',{searchId:search.searchId,suggestionId:id,endpoint,...authInfo.value[id]},{signal})
     if(signal.aborted)return
     rows[id]=result.candidate
    }catch(error){
     if(signal.aborted)return
     if(errorCode(error)==='mcpDiscoveryExpired'){
      restart()
      problem.value=errorMessage(error)
      return
     }
     failures.value[id]=errorMessage(error)
    }
   }
  }
  if(Object.keys(failures.value).length)return
  completeReview(Object.values(rows))
  completeReview=undefined
  step.value=3
 }finally{
  if(!signal.aborted){submitting.value=false;status.value=''}
 }
}

function restart(){
 stop()
 step.value=1
 review.value=undefined
 problem.value=''
 status.value=''
}

const canDiscover=computed(()=>!!profile.value&&!!description.value.trim()&&!loading.value&&!busy.value)
const selectedItem=computed(()=>suggestions.value.find(item=>item.candidateId===selected.value))
const filtered=computed(()=>suggestions.value.filter(item=>{
 if(filter.value==='key')return item.access==='api_key'||item.access==='bearer'
 if(filter.value==='all')return item.access!=='oauth'||scope.value==='all'
 return item.access===filter.value
}))
const tabs=computed(()=>[
 {id:'all' as const,label:tr('全部','All'),count:suggestions.value.filter(item=>item.access!=='oauth'||scope.value==='all').length},
 {id:'anonymous' as const,label:tr('公开访问','Public access'),count:suggestions.value.filter(item=>item.access==='anonymous').length},
 {id:'key' as const,label:'Key / Token',count:suggestions.value.filter(item=>item.access==='api_key'||item.access==='bearer').length},
 {id:'oauth' as const,label:'OAuth',count:suggestions.value.filter(item=>item.access==='oauth').length},
].filter(tab=>tab.id==='all'||tab.count>0))

function label(access:Access){
 return {anonymous:tr('公开访问','Public access'),api_key:tr('需要 API Key','API key required'),bearer:tr('需要 Token','Token required'),oauth:tr('需要 OAuth','OAuth required')}[access]
}

async function loadProfiles(){
 loading.value=true;problem.value='';profile.value=undefined
 try{
  const result=await client.request('/ai/profiles',undefined,{signal:life.signal})
  profile.value=result.Profiles?.find((item:any)=>item.default)||result.Profiles?.[0]
 }catch(error){if(!life.signal.aborted)problem.value=errorMessage(error)}
 finally{loading.value=false}
}

function stop(){
 run?.abort()
 run=undefined
 completeReview?.([])
 completeReview=undefined
 submitting.value=false
 status.value=''
 if(step.value===2)step.value=1
 busy.value=false
}
onMounted(loadProfiles)
onBeforeUnmount(()=>{stop();life.abort();client.close()})
watch(()=>props.active,active=>{if(active===false)stop()})

async function discover(more=false){
 if(!canDiscover.value||!profile.value)return
 const controller=new AbortController()
 run=controller;busy.value=true;problem.value='';status.value=''
 if(!more){review.value=undefined;round.value=undefined;suggestions.value=[];selected.value='';expanded.value='';filter.value='all'}
 try{
  const summary=await discoverMCPServices({
   previous:more?round.value:undefined,
   onRegistry:result=>{round.value=result;suggestions.value=result.suggestions;step.value=3},
   proxy:client.proxy,description:description.value,profile:profile.value,language:language.value,scope:scope.value,signal:controller.signal,
   request:(path,body,signal)=>client.request(path,body,{signal}),
   progress:({stage,candidates,checked,total})=>{
    status.value={
     plan:tr('正在分析需求…','Analyzing your request…'),
     web:tr('正在联网搜索服务文档和 GitHub README…','Searching documentation and GitHub READMEs…'),
     search:tr('正在搜索 Registry…','Searching the Registry…'),
     shortlist:tr(`已找到 ${candidates} 个候选，正在筛选…`,`Found ${candidates} candidates. Checking relevance…`),
     probe:tr(`正在验证服务 ${checked} / ${total}`,`Verifying services ${checked} / ${total}`),
     rank:tr(`已验证 ${checked} / ${total}，正在匹配工具能力…`,`Checked ${checked} / ${total}. Matching tools…`),
    }[stage]
   },
   confirm:reviewAddresses,
  })
  controller.signal.throwIfAborted()
  round.value=summary
  if(summary.webAdded)filter.value='all'
  suggestions.value=summary.suggestions
  step.value=3
  const messages=[]
  if(summary.registryStatus==='unavailable')messages.push(tr('Registry 暂不可达。','The Registry is unavailable.'))
  else if(summary.registryStatus==='partial')messages.push(tr('部分 Registry 查询失败。','Some Registry searches failed.'))
  if(summary.webStatus){
   if(summary.webSkipped)messages.push(tr('已跳过联网搜索到的地址。','Skipped the endpoints found online.'))
   else if(['failed','busy','unavailable'].includes(summary.webStatus))messages.push(tr('联网补搜未完成，可稍后重试。','Web search did not finish. Try again later.'))
   else {
    if(summary.webStatus==='partial')messages.push(tr('部分网页无法读取。','Some web sources were unavailable.'))
    messages.push(summary.webAdded?tr(`联网补搜新增 ${summary.webAdded} 项。`,`Web search added ${summary.webAdded} results.`):tr('联网补搜没有新增匹配项。','No additional matches from web search.'))
   }
  }
  if(summary.total)messages.push(tr(`已验证 ${summary.checked} / ${summary.total}，过滤 ${summary.hidden} 项。`,`Checked ${summary.checked} / ${summary.total}. Hidden: ${summary.hidden}.`))
  if(summary.timedOut)messages.push(tr('已达到验证时限。','The verification time limit was reached.'))
  if(summary.quotaLimited)messages.push(tr('MCP 验证额度不足。','The MCP verification quota was reached.'))
  if(!summary.candidates&&!summary.webSkipped)messages.push(tr('没有可供验证的地址。请重新搜索或补充 MCP 服务地址。','No endpoints to verify. Search again or supply an MCP endpoint.'))
  else if(summary.candidates&&!suggestions.value.length)messages.push(summary.hidden&&summary.hidden===summary.checked?tr('没有服务通过连接验证。','No services passed connection verification.'):tr('没有符合需求的 MCP 服务。','No MCP services match your request.'))
  status.value=messages.join(' ')
 }catch(error){
  if(!controller.signal.aborted){
   if(errorCode(error)==='mcpDiscoveryExpired')restart()
   problem.value=errorMessage(error)
   status.value=''
  }
 }finally{if(run===controller){run=undefined;busy.value=false}}
}

async function finish(){
 const item=selectedItem.value
 if(!item||item.access==='oauth'||busy.value)return
 const controller=new AbortController()
 run=controller;busy.value=true
 try{
  let preview:Preview|undefined
  if(item.access==='anonymous'&&item.previewAvailable){
   try{
    preview=await client.request('/admin/mcp/discovery/preview',{searchId:item.searchId,candidateId:item.candidateId},{signal:controller.signal})
   }catch(error){controller.signal.throwIfAborted()}
  }
  controller.signal.throwIfAborted()
  emit('selected',{...item,preview})
 }catch(error){
  if(!controller.signal.aborted)problem.value=errorMessage(error)
 }finally{if(run===controller){run=undefined;busy.value=false}}
}

function changeFilter(value:ResultFilter){
 filter.value=value
 if(!filtered.value.some(item=>item.candidateId===selected.value))selected.value=''
}
</script>
<template>
 <DialogRoot :open="!!open" @update:open="v=>{if(!v){stop();emit('close')}}">
  <DialogPortal>
   <DialogOverlay class="dialog-backdrop" />
   <DialogContent class="discovery dialog-surface" :aria-label="tr('MCP 发现','Discover MCP')">
    <DialogTitle as-child><h2>{{tr('MCP 发现','Discover MCP')}} · {{step}} / 3</h2></DialogTitle>
    <div class="discovery-body">
     <template v-if="step===1">
      <label class="description-label" for="mcp-discovery-description">{{tr('需要什么 MCP 功能？','What MCP capabilities do you need?')}}</label>
      <textarea id="mcp-discovery-description" v-model="description" :disabled="busy" maxlength="2000" :placeholder="tr('例如搜索中文新闻并读取网页正文。','For example, search the news and read the full articles.')" />
      <label class="scope">{{tr('认证范围','Authentication')}}
       <select v-model="scope" :disabled="busy">
        <option value="smart">{{tr('智能推荐','Smart recommendations')}}</option>
        <option value="anonymous">{{tr('仅公开访问','Public access only')}}</option>
        <option value="key">{{tr('允许 API Key / Token','Allow API key or token')}}</option>
        <option value="all">{{tr('全部认证方式','All authentication methods')}}</option>
       </select>
      </label>
      <p v-if="loading" role="status">{{tr('正在检查 AI 配置…','Checking AI configuration…')}}</p>
      <p v-else-if="profile" class="model">{{profile.label}} · {{profile.model}}</p>
      <p v-else role="status">{{tr('请先配置当前管理员的 AI 模型。','Configure an AI model for this administrator.')}} <a href="/member" target="_blank" rel="noopener noreferrer">{{tr('配置 AI','Configure AI')}}</a> <button type="button" @click="loadProfiles">{{tr('重新检查','Check again')}}</button></p>
     </template>
     <section v-if="step===2 && review" class="pending">
       <template v-if="review.webStatus">
        <h3>{{tr('核对联网搜索到的服务地址','Review endpoints found online')}}</h3>
        <p class="hint">{{tr('地址来自公开网页或 GitHub README，尚未验证。请核对来源，清空不希望连接的地址。','These endpoints from public pages or GitHub READMEs are unverified. Check each source and clear any URL you want to skip.')}}</p>
       </template>
       <template v-else>
       <h3>{{tr('核对 AI 推荐的服务地址','Verify AI-suggested endpoints')}}</h3>
       <p class="hint">{{tr(`Registry 找到 ${review.candidates.length} 个候选。请核对预填地址，留空可跳过该项。`,`Registry candidates: ${review.candidates.length}. Check the suggested endpoints or leave a field blank to skip it.`)}}</p>
       <p v-if="review.registryStatus==='unavailable'" class="error">{{tr('Registry 暂不可达，可继续核对下列地址。','Registry unavailable. You can still review the endpoints below.')}}</p>
       <p v-if="!hasAddress&&!review.candidates.length" role="alert">{{tr('没有可用的服务地址，请至少填写一个 MCP 端点或返回修改需求。','Enter at least one MCP endpoint or go back to change your request.')}}</p>
       </template>
       <fieldset v-for="item in pending" :key="item.suggestionId" :disabled="submitting||!!confirmed[item.suggestionId]">
        <legend>{{item.name}}</legend>
        <a v-if="item.documentationUrl||item.website" :href="item.documentationUrl||item.website" target="_blank" rel="noopener noreferrer">{{review.webStatus?item.documentationUrl:tr('核对文档','Check documentation')}}</a>
        <input v-model="address[item.suggestionId]" :aria-label="item.name+' MCP URL'" type="url" maxlength="2048" placeholder="https://example.com/mcp" />
        <p v-if="failures[item.suggestionId]" role="alert" class="error">{{failures[item.suggestionId]}}</p>
        <details>
         <summary>{{tr('认证方式与补充资料（选填）','Authentication and details (optional)')}}</summary>
        <select v-model="authInfo[item.suggestionId].auth" :aria-label="tr('官网标注的认证方式','Authentication documented by the provider')">
         <option value="">{{tr('由连接验证识别认证','Detect authentication during verification')}}</option>
         <option value="api_key">API Key</option><option value="bearer">Token</option><option value="oauth">OAuth</option>
        </select>
        <input v-if="authInfo[item.suggestionId].auth==='api_key'" v-model="authInfo[item.suggestionId].header" type="text" maxlength="80" placeholder="X-API-Key" :aria-label="tr('请求头名称','Header name')" />
        <input v-if="authInfo[item.suggestionId].auth==='api_key'||authInfo[item.suggestionId].auth==='bearer'" v-model="authInfo[item.suggestionId].credentialUrl" type="url" maxlength="2048" :placeholder="tr('凭据申请链接（选填）','Credential signup URL (optional)')" :aria-label="tr('凭据申请链接','Credential signup URL')" />
        <input v-model="authInfo[item.suggestionId].capabilityNotes" type="text" maxlength="1000" :placeholder="tr('官方文档中的功能（选填）','Documented capabilities (optional)')" :aria-label="tr('官方文档中的功能','Documented capabilities')" />
        <input v-model="authInfo[item.suggestionId].freeEvidence" type="url" maxlength="2048" :placeholder="tr('免费使用说明链接（选填）','Free tier documentation URL (optional)')" :aria-label="tr('免费使用说明链接','Free tier documentation URL')" />
        </details>
       </fieldset>
     </section>
     <p v-if="status" role="status" :class="{discovering:busy}"><span v-if="busy" class="spinner" />{{status}}</p>
     <button v-if="step===3&&!busy&&canSearchWeb" type="button" @click="discover(true)">{{round?.webStatus?tr('重试联网搜索','Retry web search'):tr('联网搜索更多','Search the web for more')}}</button>
     <template v-if="step===3&&suggestions.length">
      <div class="actions" :aria-label="tr('按认证方式筛选','Filter by authentication')">
       <button v-for="tab in tabs" :key="tab.id" type="button" :aria-pressed="filter===tab.id" @click="changeFilter(tab.id)">{{tab.label}} {{tab.count}}</button>
      </div>
      <div class="recommendations">
       <article v-for="item in filtered" :key="item.candidateId" :class="{chosen:selected===item.candidateId}">
        <div class="recommendation-heading">
         <input v-if="item.access!=='oauth'" v-model="selected" type="radio" name="mcp-recommendation" :value="item.candidateId" :aria-label="item.name" />
         <button type="button" class="recommendation-title" :aria-expanded="expanded===item.candidateId" @click="expanded=expanded===item.candidateId?'':item.candidateId">
          <strong>{{item.name}}</strong><span class="hint">{{label(item.access)}}</span>
         </button>
        </div>
        <div class="recommendation-detail">
         <p v-if="item.reason">{{item.reason}}</p>
         <p v-if="item.access==='anonymous'" class="hint">{{tr('已验证工具列表','Tool list verified')}}<span v-if="item.matchedTools.length"> · {{item.matchedTools.join(' · ')}}</span></p>
         <p v-else class="hint">{{item.access==='oauth'?tr('当前版本暂不支持 OAuth 配置。','OAuth setup is unavailable in this version.'):(item.evidence==='official_docs'?tr('功能来自已核对文档，凭据待验证。','Capabilities are based on reviewed documentation. Credentials require verification.'):tr('功能来自目录资料，凭据待验证。','Capabilities are based on directory information. Credentials require verification.'))}}</p>
         <template v-if="expanded===item.candidateId">
          <p v-if="item.description">{{item.description}}</p>
          <p v-if="item.missing.length">{{tr('缺失能力','Missing capabilities')}} · {{item.missing.join(' · ')}}</p>
          <p v-if="item.header"><code>{{item.header}}</code></p>
          <p><code>{{item.endpoint}}</code></p>
          <p class="hint">{{item.sources.map(source=>source==='ai'?tr('AI 推荐','AI suggestion'):source==='web'?tr('联网搜索','Web search'):source==='manual'?tr('手动填写','Manual'):'Registry').join(' · ')}} · {{formatDate(item.checkedAt)}} · {{item.latencyMs}} ms</p>
          <p v-if="item.credentialUrl"><a :href="item.credentialUrl" target="_blank" rel="noopener noreferrer">{{tr('申请凭据','Get credentials')}}</a></p>
          <p v-if="item.freeEvidence"><a :href="item.freeEvidence" target="_blank" rel="noopener noreferrer">{{tr('免费使用说明','Free tier documentation')}}</a></p>
          <a v-if="item.documentationUrl" :href="item.documentationUrl" target="_blank" rel="noopener noreferrer">{{tr('服务文档','Service documentation')}}</a>
         </template>
        </div>
       </article>
      </div>
     </template>
     <p v-if="problem" role="alert" class="error">{{problem}}</p>
    </div>
    <footer>
     <button v-if="step===2&&review?.webStatus" type="button" :disabled="submitting" @click="continueReview(true)">{{tr('跳过剩余项','Skip remaining')}}</button>
     <button v-else-if="step!==1" type="button" @click="restart">{{tr('上一步','Back')}}</button><span/>
     <button type="button" @click="stop();emit('close')">{{tr('取消','Cancel')}}</button>
     <button v-if="step===1" type="button" class="primary" :disabled="!canDiscover" @click="discover()">{{tr('开始发现','Start discovery')}}</button>
     <template v-else-if="step===2 && review">
      <button v-if="!review.webStatus && hasAddress && (review.candidates.length||Object.keys(confirmed).length)" type="button" :disabled="submitting" @click="continueReview(true)">{{Object.keys(confirmed).length?tr('跳过剩余项','Skip remaining'):tr('仅用 Registry','Registry only')}}</button>
      <button type="button" class="primary" :disabled="submitting||(!hasAddress&&!review.candidates.length)" @click="continueReview(false)">{{hasAddress||review.webStatus?tr('确认地址并继续','Confirm endpoints and continue'):tr('仅用 Registry 继续','Continue with Registry only')}}</button>
     </template>
     <button v-else-if="!busy&&!suggestions.length" type="button" class="primary" @click="restart">{{tr('重新搜索','Search again')}}</button>
     <button v-else type="button" class="primary" :disabled="!selectedItem||busy" @click="finish">{{tr('添加服务','Add service')}}</button>
    </footer>
   </DialogContent>
  </DialogPortal>
 </DialogRoot>
</template>
<style scoped>
.discovery{width:min(720px,calc(100vw - 32px));max-height:88dvh;display:flex;flex-direction:column;padding:0;overflow:hidden;background:var(--surface);border:1px solid var(--border);border-radius:var(--radius-xl);box-shadow:var(--shadow-3)}
h2{margin:0;padding:18px 24px;font-size:16px;border-bottom:1px solid var(--border-soft)}
.discovery-body{padding:18px 24px;min-height:0;overflow:auto;font-size:13px}
.description-label{display:block;margin-bottom:8px}
textarea{width:100%;min-height:130px;resize:vertical}
.model,.hint{color:var(--text-muted);font-size:12px;line-height:1.6}
.discovering{display:flex;align-items:center;gap:8px}
.spinner{width:14px;height:14px;border:2px solid var(--border);border-top-color:var(--accent);border-radius:50%;animation:spin .8s linear infinite}
@keyframes spin{to{transform:rotate(360deg)}}
.recommendations{display:grid;gap:8px}
article{border:1px solid var(--border);border-radius:var(--radius-md);overflow:hidden}
article.chosen{border-color:var(--accent)}
.recommendation-heading{display:flex;align-items:center;gap:10px;padding:10px 12px;background:var(--surface-2)}
.recommendation-heading input{width:auto;margin:0;flex:none}
.recommendation-title{display:flex;align-items:center;justify-content:space-between;flex:1;min-width:0;padding:0;border:0;background:none;text-align:left;color:var(--text);font:inherit}
.recommendation-title strong{overflow-wrap:anywhere}
.recommendation-detail{padding:0 16px 14px;overflow-wrap:anywhere}
.recommendation-detail p{line-height:1.6}
.recommendation-detail .setup{white-space:pre-wrap}
footer{display:flex;align-items:center;gap:8px;padding:12px 24px;border-top:1px solid var(--border);background:var(--surface-2)}
footer span{flex:1}
.scope,.pending fieldset,.pending details[open]{display:grid;gap:6px;margin-top:12px}
.pending fieldset{min-width:0;padding:12px;border:1px solid var(--border);border-radius:var(--radius-md)}
.pending input,.pending select{min-width:0;width:100%}
.pending summary{cursor:pointer;color:var(--text-muted)}
.pending legend{font-weight:600}
footer{flex-wrap:wrap}
.pending h3{margin:0}
.actions{display:flex;gap:8px;flex-wrap:wrap;margin:12px 0}
.actions [aria-pressed=true]{border-color:var(--accent);color:var(--accent)}
</style>
