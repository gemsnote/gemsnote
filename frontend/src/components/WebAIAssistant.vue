<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from "vue";
import { RouterLink, useRouter } from "vue-router";
import UiIcon from "./UiIcon.vue";
import { captureAIClient, type AIRequest } from "../ai";
import type { Params } from "../api";
import {
  AIHarness,
  type Authorization,
  type Change,
  type NoteDocument,
  type MCPFailure,
} from "../aiHarness";
import { errorMessage } from "../errors";
import { language } from "../i18n";
import { confirmAction } from "../dialogs";
import type {MCPConnection,MCPTool} from '../mcp';
import { DialogContent, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui';

const props = defineProps<{
  noteId: string;
  open: boolean;
  accountId: string;
  mcpConfigured?:boolean;
  mcpProbeSupported?:boolean;
  metadata: import("../globalAssistant").AssistantContext;
  prepare: () => Promise<unknown>;
  changed: (id: string) => Promise<void>;
  save: (
    payload: Params,
    signal: AbortSignal,
    request: AIRequest,
  ) => Promise<NoteDocument>;
}>();
const emit=defineEmits<{'update:open':[value:boolean]}>();
const tr = (zh: string, en: string) => (language.value === "en-US" ? en : zh);
const client = captureAIClient();
const router = useRouter();
const expanded=computed({get:()=>props.open,set:value=>emit('update:open',value)});
const busy = ref(false),
  problem = ref(""),
  prompt = ref(""),
  selected = ref(""),
  mode = ref<Authorization>("ask");
const profiles = ref<
  {
    id: string;
    label: string;
    model: string;
    version: number;
    default: boolean;
  }[]
>([]);
const messages = ref<{ role: string; text: string }[]>([]),
  phase = ref(""),
  diff = ref<Change>(),
  lastSaved = ref<Change>(),
  reviewing = ref(false);
const editingIndex = ref(-1),
  editDraft = ref("");
const permission = ref<{ description: string; always: boolean; retry?:boolean }>(),
  remember = ref(false);
const streaming = ref("");
type AISession = {
  id: string;
  noteId: string;
  noteTitle?: string;
  title: string;
  updatedAt: number;
  state: any;
  messages: { role: string; text: string }[];
  profile: string;
  mode: Authorization;
  grants: string[];
  mcpDisabled: string[];
  mcpDisabledTools: string[];
};
const sessions = ref<AISession[]>([]);
const activeSessionId = ref("");
const loadingConversation = ref(false);
let openGeneration = 0;
const sessionMenu = ref(false);
const noteSwitchPrompt = ref(false);
const conversation = ref<HTMLElement>();
const followConversation = ref(true);
function scrollConversation() {
  const element = conversation.value;
  if (element && followConversation.value) element.scrollTop = element.scrollHeight;
}
function jumpToLatest() {
  followConversation.value = true;
  scrollConversation();
}
function trackConversationScroll() {
  const element = conversation.value;
  if (element) followConversation.value = element.scrollHeight - element.scrollTop - element.clientHeight <= 48;
}
watch([busy, expanded], ([running, visible], [wasRunning, wasVisible]) => {
  if ((running && !wasRunning) || (visible && !wasVisible)) {
    followConversation.value = true;
    void nextTick(scrollConversation);
  }
});
watch(
  [() => messages.value.length, streaming, phase, problem, permission, reviewing, diff],
  scrollConversation,
  { flush: 'post' },
);

const floating=ref<HTMLElement>(),position=ref({x:24,y:70}),activeContext=ref<any>();
const contextLabel=computed(()=>{
 const context=(busy.value?activeContext.value:props.metadata) as any;
 return context?.id?tr('当前笔记：','Current note: ')+context.title:context?.selectedNotebookId?tr('当前笔记本：','Current notebook: ')+context.selectedNotebookTitle:tr('所有笔记和笔记本','All notes and notebooks');
});
let endDrag:(()=>void)|undefined,positioned=false;
const positionKey=`gemsnote:ai-position:${props.accountId}`;
try {
 const saved=JSON.parse(localStorage.getItem(positionKey)||'null');
 if(saved&&Number.isFinite(saved.x)&&Number.isFinite(saved.y)){position.value={x:saved.x,y:saved.y};positioned=true}
}catch{}
function savePosition(){try{localStorage.setItem(positionKey,JSON.stringify(position.value))}catch{}}
function clampPosition(){const box=floating.value;if(!box)return;position.value={x:Math.max(8,Math.min(position.value.x,window.innerWidth-box.offsetWidth-8)),y:Math.max(8,Math.min(position.value.y,window.innerHeight-box.offsetHeight-8))}}
let panelAnimation:Animation|undefined;
function cancelPanelAnimation(){panelAnimation?.cancel();panelAnimation=undefined}
function animatePanel(element:Element,done:()=>void,opening:boolean){
 cancelPanelAnimation();
 const panel=element as HTMLElement;
 if(!opening){endDrag?.();savePosition()}
 const button=Array.from(document.querySelectorAll<HTMLElement>('.global-ai-button')).find(item=>item.getClientRects().length>0);
 if(!button||!panel.animate||window.matchMedia('(prefers-reduced-motion: reduce)').matches){done();return}
 const target=button.getBoundingClientRect();
 const collapsed={transform:`translate(${target.left-panel.offsetLeft}px,${target.top-panel.offsetTop}px) scale(${target.width/panel.offsetWidth},${target.height/panel.offsetHeight})`,opacity:0.15,transformOrigin:'top left'};
 const expandedFrame={transform:'translate(0,0) scale(1,1)',opacity:1,transformOrigin:'top left'};
 const animation=panel.animate(opening?[collapsed,expandedFrame]:[expandedFrame,collapsed],{duration:opening?260:200,easing:'cubic-bezier(.2,.8,.2,1)'});
 panelAnimation=animation;
 animation.onfinish=()=>{if(panelAnimation===animation)panelAnimation=undefined;done()};
}
async function enterPanel(element:Element,done:()=>void){await nextTick();clampPosition();await nextTick();if(!props.open||!element.isConnected){done();return}animatePanel(element,done,true)}
function leavePanel(element:Element,done:()=>void){animatePanel(element,done,false)}
function startDrag(event:PointerEvent){
 if(event.button!==0||(event.target as HTMLElement).closest('button,a,input,select'))return;
 event.preventDefault();endDrag?.();
 const initial={...position.value},x=event.clientX,y=event.clientY;
 const move=(e:PointerEvent)=>{position.value={x:initial.x+e.clientX-x,y:initial.y+e.clientY-y};clampPosition()};
 const stop=()=>{window.removeEventListener('pointermove',move);window.removeEventListener('pointerup',stop);window.removeEventListener('pointercancel',stop);endDrag=undefined;savePosition()};
 endDrag=stop;window.addEventListener('pointermove',move);window.addEventListener('pointerup',stop);window.addEventListener('pointercancel',stop);
}
onMounted(()=>window.addEventListener('resize',clampPosition));
const pendingSave = ref(false);
const pendingMCP=ref(false);
const mcpOpen=ref(false),mcpLoading=ref(false),mcpProblem=ref('');
const mcpServices=ref<MCPConnection[]>([]),mcpTools=ref<MCPTool[]>([]),mcpTotal=ref(0),mcpDisabled=ref<string[]>([]),mcpDisabledTools=ref<string[]>([]);
async function loadMCPTools(){
 if(mcpLoading.value)return
 mcpLoading.value=true;mcpProblem.value=''
 try{const tools=await client.request('/mcp/tools',{serviceIds:mcpServices.value.map(s=>s.service.id),offset:mcpTools.value.length,limit:20});if(!disposed){mcpTools.value.push(...tools.Tools);mcpTotal.value=tools.Total}}
 catch(error){mcpProblem.value=errorMessage(error);throw error}
 finally{mcpLoading.value=false}
}
function toggleMCPService(id:string){mcpDisabled.value=mcpDisabled.value.includes(id)?mcpDisabled.value.filter(value=>value!==id):[...mcpDisabled.value,id];persist()}
function toggleMCPTool(tool:MCPTool){const key=`${tool.serviceId}:${tool.name}`;mcpDisabledTools.value=mcpDisabledTools.value.includes(key)?mcpDisabledTools.value.filter(value=>value!==key):[...mcpDisabledTools.value,key];persist()}
let disposed = false;
const controller = shallowRef<AbortController>();
const remoteSaveTimers = new Map<string, number>();
const remoteSaveQueues = new Map<string, Promise<void>>();
function saveRemote(item: AISession) {
  const previous = remoteSaveQueues.get(item.id) || Promise.resolve();
  const next = previous.catch(() => undefined).then(async () => {
    await client.request('/ai/client-sessions', {id:item.id,noteId:item.noteId,title:item.title,snapshot:item}, {method:'POST'});
  }).catch(error => {
    if (!disposed) problem.value = tr('AI 会话未保存到服务端：','AI conversation was not saved to the server: ') + errorMessage(error);
  });
  remoteSaveQueues.set(item.id, next);
  return next;
}
function hasConversation(item: AISession) {
  return !!(item.messages?.length || item.state?.pendingWrite || item.state?.pendingMCP);
}
function scheduleRemoteSave(item: AISession, immediate = false) {
  if (!hasConversation(item)) return;
  window.clearTimeout(remoteSaveTimers.get(item.id));
  const snapshot = JSON.parse(JSON.stringify(item)) as AISession;
  if (immediate) void saveRemote(snapshot);
  else remoteSaveTimers.set(item.id, window.setTimeout(() => { remoteSaveTimers.delete(item.id); void saveRemote(snapshot); }, 400));
}
let answerPermission: ((value: boolean | "session") => void) | undefined,
  answerReview: ((value: boolean) => void) | undefined;
const grants = new Set<string>();
const phaseText = computed(
  () =>
    (
      ({
        thinking: tr("正在处理…", "Working…"),
        read_note: tr("读取笔记", "Reading note"),
        search_notes: tr("搜索笔记", "Searching notes"),
        list_notebooks: tr("读取笔记本列表", "Listing notebooks"),
        search_notebooks:tr('搜索笔记本','Searching notebooks'),
        create_notebook:tr('创建笔记本','Creating notebook'),
        rename_notebook:tr('重命名笔记本','Renaming notebook'),
        move_notebook:tr('移动笔记本','Moving notebook'),
        organize_notebooks:tr('调整笔记本结构','Reorganizing notebooks'),
        edit_note: tr("编辑笔记", "Editing note"),
        copy_content: tr("复制内容", "Copying content"),
        create_note: tr("创建笔记", "Creating note"),
        move_note: tr("移动笔记", "Moving note"),
        delete_note: tr("删除笔记", "Deleting note"),
        share_note: tr("共享笔记", "Sharing note"),
        mcp_find_tools: tr('查找 MCP 工具','Finding MCP tools'),
        mcp_call_tool: tr('调用 MCP 工具','Calling MCP tool'),
      }) as Record<string, string>
    )[phase.value] || "",
);

function stop() {
  controller.value?.abort();
  streaming.value = "";
  answerPermission?.(false);
  answerPermission = undefined;
  permission.value = undefined;
  answerReview?.(false);
  answerReview = undefined;
  reviewing.value = false;
}
function collapse() {
  stop();
  mcpOpen.value=false;
  expanded.value = false;
}
async function open(generation: number) {
  const active = () => !disposed && props.open && generation === openGeneration;
  problem.value = "";
  if(!positioned){position.value={x:Math.max(8,window.innerWidth-664),y:70};positioned=true}
  await nextTick();clampPosition();jumpToLatest();
  if (!active()) return;
  try {
    const result = await client.request("/ai/profiles");
    if (!active()) return;
    profiles.value = Array.isArray(result.Profiles) ? result.Profiles : [];
    if (!profiles.value.some(profile=>profile.id===selected.value))
      selected.value =
        (profiles.value.find((p) => p.default) || profiles.value[0])?.id || "";
  } catch (error) {
    if (active()) problem.value = errorMessage(error);
  }
  if (!active()) return;
  try {
    const remote = await client.request(`/ai/client-sessions?noteId=${encodeURIComponent(props.noteId || 'unlinked')}`);
    if (!active()) return;
    if (Array.isArray(remote.Sessions)) {
      const known = new Map(sessions.value.map(item => [item.id, item]));
      for (const item of remote.Sessions as any[]) if (item?.id && item.snapshot) {
        try {
          const snapshot = typeof item.snapshot === 'string' ? JSON.parse(item.snapshot) : item.snapshot;
          const remoteItem = {...item, ...snapshot, id:item.id, noteId:(item.noteId || '').trim(), noteTitle:item.noteTitle || snapshot.noteTitle, title:item.title, updatedAt:typeof snapshot.updatedAt === 'number' ? snapshot.updatedAt : (Date.parse(item.updatedAt)||Date.now())};
          const local = known.get(item.id);
          if (local && local.updatedAt >= remoteItem.updatedAt) { if (local.updatedAt > remoteItem.updatedAt) scheduleRemoteSave(local); continue; }
          if (hasConversation(remoteItem)) known.set(item.id, remoteItem);
        } catch {}
      }
      sessions.value = [...known.values()].sort((a,b)=>b.updatedAt-a.updatedAt);
    }
  } catch {
    // A failed history request must not prevent the model and local conversation from loading.
  }
  if (!active()) return;
  const previousId = activeSessionId.value;
  restoreForCurrentNote();
  if (previousId !== activeSessionId.value) cacheSessions();
  if (!profiles.value.some(profile=>profile.id===selected.value))
    selected.value = (profiles.value.find(profile=>profile.default)||profiles.value[0])?.id || '';
  loadingConversation.value = false;
  void nextTick(jumpToLatest);
  try {
    const mcpReady=props.mcpConfigured||(props.mcpProbeSupported&&(await client.request("/ai/capabilities")).MCP?.Configured===true);
    if(mcpReady){
      const services=await client.request('/mcp/services');if(!active())return;
      mcpServices.value=(services.Services as MCPConnection[]).filter(s=>s.enabled);
      mcpTools.value=[];mcpTotal.value=0;if(mcpServices.value.length)await loadMCPTools();
    }
  } catch (error) {
    if (active()) problem.value = errorMessage(error);
  }
}
watch([() => props.open, () => props.metadata.openingNote], ([value, openingNote], [wasOpen]) => {
  // Once open, keep the explicit conversation choice when switching notes.
  if (value && wasOpen && !loadingConversation.value) return;
  const generation = ++openGeneration;
  loadingConversation.value = value;
  if (value) {
    if (openingNote) return;
    void open(generation).finally(() => {
      if (generation === openGeneration) loadingConversation.value = false;
    });
  } else {
    stop();
    sessionMenu.value = false;
    sessions.value = sessions.value.filter(hasConversation);
    if (!currentSession()) activeSessionId.value = '';
    mcpOpen.value = false;
    endDrag?.();
  }
}, {immediate: true});
function authorize(description: string, always = false): Promise<boolean> {
  const scope=description;
  if (!always && grants.has(scope)) return Promise.resolve(true);
  remember.value = false;
  permission.value = { description, always };
  return new Promise((resolve) => {
    answerPermission = (value) => {
      if (value === "session" && !always) {grants.add(scope);persist();}
      resolve(!!value);
    };
  });
}
function retryMCP(failure:MCPFailure):Promise<boolean>{
  remember.value=false;
  permission.value={description:JSON.stringify({operation:'mcp_retry',...failure}),always:true,retry:true};
  return new Promise(resolve=>{answerPermission=value=>resolve(value===true)});
}
function permissionAnswer(allowed: boolean) {
  answerPermission?.(allowed && remember.value ? "session" : allowed);
  answerPermission = undefined;
  permission.value = undefined;
}
function permissionLabel(description: string) {
  if(description.startsWith('private-notebook:'))return tr('私有笔记本 · 本次访问需单独授权','Private notebook · confirm this access separately')+' · '+description.slice(17);
  if (description.startsWith("private:"))
    return tr("私有笔记 · 本次读取需单独授权", "Private note · confirm this read separately") + " · " + description.slice(8);
  if (description === "list_notebooks")
    return tr("笔记本列表", "Notebook list");
  if (description === "search_notes")
    return tr("可访问笔记的标题搜索", "Search titles of accessible notes");
  if(description==='search_notebooks')return tr('搜索笔记本名称和路径','Search notebook names and paths');
  try {
    const item = JSON.parse(description);
    if(item.operation==='mcp_retry')return [`${item.service} · ${item.tool}`,item.code?errorMessage(item.code):item.detail,item.uncertain?(item.risk==='read'?tr('上次读取结果未确认，将重新发起读取。','The previous read is unconfirmed. A retry starts a new read.'):tr('上次执行结果未确认；重试可能造成重复写入、发送或付费，请先核对外部服务。','The previous outcome is unknown. Retrying may duplicate writes, messages or charges. Check the external service first.')):tr('重试会再次执行相同工具和参数。','Retrying will call the same tool with the same arguments again.'),JSON.stringify(item.arguments,null,2)].filter(Boolean).join('\n');
    if(item.operation==='mcp_call_tool')return [tr('外部 MCP 调用','External MCP call'),`${item.service} · ${item.tool}`,item.identity==='public'?tr('使用管理员配置的公共身份','Uses the administrator-configured shared identity'):tr('使用当前用户的个人身份','Uses your personal identity'),item.privateNoteIds?.length||item.privateNotebookIds?.length?tr('可能包含私有内容；本次授权与模型读取授权独立。','May include private data. This consent is separate from model access.'): '',...(item.privateNoteIds||[]),...(item.privateNotebookIds||[]),JSON.stringify(item.arguments,null,2)].filter(Boolean).join('\n');
    if(item.operation==='create_notebook')return [tr('创建笔记本','Create notebook'),item.title,tr('上级：','Parent: ')+(item.parent||tr('根目录','Root'))].join('\n');
    if(['rename_notebook','move_notebook','organize_notebooks'].includes(item.operation))return [tr('确认调整笔记本结构','Review notebook changes'),...item.changes.map((change:any)=>`${change.before} → ${change.after}`),tr('逐项执行；失败或取消时保留已完成的修改。','Changes apply one at a time. Completed changes remain if execution fails or is cancelled.')].join('\n');
    const operation = (
      {
        move_note: tr("移动笔记", "Move note"),
        delete_note: tr("移入回收站", "Move to trash"),
        share_note: tr("共享笔记", "Share note"),
      } as Record<string, string>
    )[item.operation];
    if (operation)
      return [operation, item.note, item.destination||item.notebookId, item.username]
        .filter(Boolean)
        .join(" · ");
  } catch {}
  return tr("笔记 ", "Note ") + description;
}
async function review(change: Change) {
  diff.value = change;
  await nextTick();
  if (mode.value === "full") return true;
  reviewing.value = true;
  return new Promise<boolean>((resolve) => {
    answerReview = resolve;
  });
}
function reviewAnswer(allowed: boolean) {
  answerReview?.(allowed);
  answerReview = undefined;
  reviewing.value = false;
  if (!harness.pendingWrite) diff.value = undefined;
}
const ui = {
  authorize,
  retryMCP,
  review,
  mcpServices:()=>mcpServices.value.map(s=>s.service.id).filter(id=>!mcpDisabled.value.includes(id)),
  mcpAllowed:(serviceId:string,name:string)=>!mcpDisabledTools.value.includes(`${serviceId}:${name}`),
  mcpEvent:(event:{service:string;tool:string;state:string;summary?:string})=>{
    if(disposed)return;
    const state=({running:tr('正在调用','Calling'),completed:tr('已完成','Completed'),error:tr('工具返回错误','Tool returned an error'),unknown:tr('结果未确认','Result unknown')} as Record<string,string>)[event.state]||event.state;
    messages.value.push({role:'mcp',text:`${event.service} · ${event.tool} · ${state}${event.summary?'\n'+event.summary:''}`});
    persist();
  },
  beforeWrite: () => props.prepare(),
  changed: async (id: string) => {
    await props.changed(id);
    lastSaved.value = harness.changes.at(-1);
    if (diff.value) diff.value = { ...diff.value };
  },
  save: (payload: Params, signal: AbortSignal) =>
    props.save(payload, signal, client.request),
  proxy: client.proxy,
  checkpoint: persist,
  warning: (code:string) => {
    if(disposed)return;
    if(code.startsWith('mcp')){problem.value=errorMessage(code);return}
    problem.value = tr(
      "笔记已保存，界面刷新尚未完成，请重新打开笔记。",
      "The note was saved. Reopen it to refresh the displayed content.",
    );
  },
  partial: (text: string) => {
    if (!disposed) streaming.value += text;
  },
  status: (text: string) => {
    if (!disposed) {
      phase.value = text;
      if (text === "thinking") streaming.value = "";
    }
  },
  message: (text: string) => {
    if (!disposed) {
      streaming.value = "";
      messages.value.push({ role: "assistant", text });
      persist();
    }
  },
};
let harness = new AIHarness(client.request, props.noteId, ui, () => mode.value);
const cacheKey = `gemsnote:ai-harness:${props.accountId}:global`;
function newSession(noteId = props.noteId): AISession {
  return { id: crypto.randomUUID().replaceAll('-', '').slice(0, 24), noteId, noteTitle: noteId === (props.metadata as any)?.id ? (props.metadata as any)?.title : undefined, title: tr('新会话', 'New session'), updatedAt: Date.now(), state: new AIHarness(client.request, noteId, ui, () => mode.value).snapshot(), messages: [], profile: selected.value, mode: 'ask', grants: [], mcpDisabled: [], mcpDisabledTools: [] };
}
function currentSession() { return sessions.value.find(item => item.id === activeSessionId.value); }
// Keep the active session even when it predates the 30 most recent entries.
function recentSessions(items: AISession[]) {
  const recent = items.slice(0, 30);
  const active = items.find(item => item.id === activeSessionId.value);
  if (active && !recent.includes(active)) recent[recent.length - 1] = active;
  return recent;
}
function restoreForCurrentNote() {
  const previous = currentSession();
  const match = previous?.noteId === props.noteId
    ? previous
    : sessions.value.find(item => item.noteId === props.noteId);
  const session = match ?? newSession();
  activeSessionId.value = session.id;
  sessions.value = recentSessions(sessions.value);
  if (!match) sessions.value.unshift(session);
  restoreSession(session);
}
function restoreSession(session: AISession) {
  stop();
  mode.value = session.mode === 'read' || session.mode === 'full' ? session.mode : 'ask';
  harness = new AIHarness(client.request, session.noteId || "", ui, () => mode.value, session.state, session.profile);
  editingIndex.value = -1;
  messages.value = (session.messages ?? []).map(item => ({ ...item }));
  grants.clear();
  for (const scope of session.grants ?? []) grants.add(scope);
  mcpDisabled.value = [...(session.mcpDisabled ?? [])];
  mcpDisabledTools.value = [...(session.mcpDisabledTools ?? [])];
  selected.value = session.profile || '';
  lastSaved.value = harness.changes.at(-1);
  pendingSave.value = !!harness.pendingWrite;
  diff.value = harness.pendingWrite?.change;
  pendingMCP.value = !!harness.pendingMCP;
  noteSwitchPrompt.value = false;
}
function sessionTitle(items: { role: string; text: string }[], fallback: string) {
  const first = items.find(item => item.role === 'user')?.text.trim();
  return (first || fallback).slice(0, 40);
}
try {
  const stored = JSON.parse(sessionStorage.getItem(cacheKey) || "null");
  if (stored && Array.isArray(stored.sessions)) {
    sessions.value = stored.sessions.filter((item: any) => item && typeof item.id === 'string' && hasConversation(item)).slice(0, 30);
    for (const item of sessions.value) item.noteId = (item.noteId || '').trim();
    activeSessionId.value = sessions.value.some(item => item.id === stored.activeSessionId) ? stored.activeSessionId : sessions.value[0]?.id || '';
    if (activeSessionId.value) restoreSession(currentSession()!);
  } else if (
    stored &&
    /^[a-f\d]{24}$/.test(stored.state?.conversationId) &&
    Array.isArray(stored.state.messages) &&
    Array.isArray(stored.messages)
  ) {
    harness = new AIHarness(
      client.request,
      props.noteId,
      ui,
      () => mode.value,
      stored.state,
      stored.profile,
    );
    const migrated: AISession = { id: crypto.randomUUID().replaceAll('-', '').slice(0, 24), noteId: stored.state.noteId || props.noteId, noteTitle: stored.state.noteId === (props.metadata as any)?.id ? (props.metadata as any)?.title : undefined, title: sessionTitle(stored.messages, tr('旧会话', 'Previous session')), updatedAt: Date.now(), state: stored.state, messages: stored.messages, profile: stored.profile || '', mode: 'ask', grants: stored.grants || [], mcpDisabled: stored.mcpDisabled || [], mcpDisabledTools: stored.mcpDisabledTools || [] };
    sessions.value = [migrated];
    activeSessionId.value = migrated.id;
    messages.value = migrated.messages;
    if(Array.isArray(stored.grants)&&stored.grants.length<=200)
      for(const scope of stored.grants)if(typeof scope==='string'&&scope.length<=2048)grants.add(scope);
    if(Array.isArray(stored.mcpDisabled))mcpDisabled.value=stored.mcpDisabled.filter((id:unknown)=>typeof id==='string'&&/^[a-f\d]{24}$/.test(id)).slice(0,20);
    if(Array.isArray(stored.mcpDisabledTools))mcpDisabledTools.value=stored.mcpDisabledTools.filter((key:unknown)=>typeof key==='string'&&/^[a-f\d]{24}:/.test(key)&&key.length<=153).slice(0,5120);
    lastSaved.value = harness.changes.at(-1);
    if (harness.pendingWrite) {
      pendingSave.value = true;
      diff.value = harness.pendingWrite.change;
    }
    selected.value = stored.profile || "";
  }
} catch {}
pendingMCP.value=!!harness.pendingMCP;
async function recoverMCP(acknowledge=false){
 if(busy.value)return;
 if(acknowledge){if(!await confirmAction(tr('确认已核对外部服务的执行结果？此操作仅解除等待，不会重试或撤销调用。','Have you checked the external result? This only clears the pending state; it does not retry or undo the call.')))return;harness.acknowledgeMCP();problem.value='';persist();return}
 const { signal } = controller.value = new AbortController();
 busy.value=true;problem.value='';
 try{const result=await harness.recoverMCP(signal);if(result)messages.value.push({role:'mcp',text:tr('已取回 MCP 结果：','Recovered MCP result: ')+String(result.text||'').slice(0,300)})}catch(e){if(!signal.aborted)problem.value=errorMessage(e)}finally{busy.value=false;controller.value=undefined;persist()}
}
function persist() {
  pendingSave.value = !!harness.pendingWrite;
  lastSaved.value = harness.changes.at(-1);
  if (!pendingSave.value && !reviewing.value) diff.value = undefined;
  pendingMCP.value=!!harness.pendingMCP;
  const item = currentSession();
  if (item) {
    item.state = harness.snapshot(); item.messages = messages.value.map(value => ({ ...value }));
    item.profile = selected.value; item.mode = mode.value; item.grants = [...grants];
    item.mcpDisabled = [...mcpDisabled.value]; item.mcpDisabledTools = [...mcpDisabledTools.value];
    item.title = sessionTitle(item.messages, item.title || tr('新会话', 'New session')); item.updatedAt = Date.now();
  }
  sessions.value.sort((a,b) => b.updatedAt-a.updatedAt);
  cacheSessions();
  if (item) scheduleRemoteSave(item);
}
function cacheSessions() {
  const saved = recentSessions(sessions.value.filter(hasConversation));
  const active = saved.find(item => item.id === activeSessionId.value);
  try {
    sessionStorage.setItem(cacheKey, JSON.stringify({version: 2, activeSessionId: active?.id || '', sessions: saved}));
  } catch {
    problem.value = tr(
      "浏览器无法缓存 AI 会话，刷新后可能无法恢复对话。",
      "The browser could not cache this AI conversation. Reloading may lose the conversation.",
    );
    const item = active || saved[0];
    try { if (item) sessionStorage.setItem(cacheKey, JSON.stringify({version: 2, activeSessionId: item.id, sessions: [item]})); } catch {}
  }
}
function createSession() {
  if (loadingConversation.value || busy.value || pendingSave.value || pendingMCP.value) return;
  const item = newSession(props.noteId);
  sessions.value.unshift(item); activeSessionId.value = item.id;
  restoreSession(item); sessionMenu.value = false;
}
async function removeSession(id: string) {
  if (loadingConversation.value || busy.value || pendingSave.value || pendingMCP.value) return;
  const item = sessions.value.find(value => value.id === id);
  if (!item || !await confirmAction(tr('删除此会话及其记录？', 'Delete this conversation and its history?'))) return;
  if (busy.value || pendingSave.value || pendingMCP.value) return;
  window.clearTimeout(remoteSaveTimers.get(id));
  remoteSaveTimers.delete(id);
  await remoteSaveQueues.get(id);
  if (hasConversation(item)) {
    try { await client.request(`/ai/client-sessions/${id}`, undefined, {method:'DELETE'}); }
    catch (error) { problem.value = errorMessage(error); return; }
  }
  sessions.value = sessions.value.filter(value => value.id !== id);
  if (id === activeSessionId.value) restoreForCurrentNote();
  sessionMenu.value = false;
  cacheSessions();
}
function switchSession(id: string) {
  if (loadingConversation.value || id === activeSessionId.value || busy.value || pendingSave.value || pendingMCP.value) return;
  const item = sessions.value.find(value => value.id === id); if (!item) return;
  activeSessionId.value = id; restoreSession(item); sessionMenu.value = false; problem.value = ""; cacheSessions();
  if (item.noteId && item.noteId !== props.noteId) void router.push(`/note/${item.noteId}`);
}
async function acceptNoteSwitch(create: boolean) {
  noteSwitchPrompt.value = false;
  if (create) createSession();
  else { const item = currentSession(); if (item) { item.noteId = props.noteId; item.noteTitle = (props.metadata as any)?.title; harness.setCurrentNote(props.noteId); persist(); } }
}
watch(() => props.noteId, value => {
  if (!props.open || loadingConversation.value) return;
  if (value === (currentSession()?.noteId || '')) {
    noteSwitchPrompt.value = false;
    return;
  }
  if (messages.value.length) {
    noteSwitchPrompt.value = true;
    void nextTick(jumpToLatest);
  }
  else { const item = currentSession(); if (item) { item.noteId = value; item.noteTitle = (props.metadata as any)?.title; harness.setCurrentNote(value); persist(); } }
});
watch(() => (props.metadata as any)?.title, title => {
  const item = currentSession();
  if (item && item.noteId && item.noteId === props.noteId && title) item.noteTitle = title;
});
async function runText(text: string, fromIndex = -1) {
  if(fromIndex>=0&&pendingMCP.value)return;
  if (loadingConversation.value || busy.value || pendingSave.value || pendingMCP.value || !text.trim() || !selected.value)
    return;
  const profile = profiles.value.find((p) => p.id === selected.value);
  if (!profile) return;
  busy.value = true;
  problem.value = "";
  const { signal } = controller.value = new AbortController();
  try {
    if (fromIndex >= 0) {
      if (messages.value[fromIndex]?.role !== "user")
        throw new Error("aiInvalidTask");
      messages.value.splice(fromIndex);
      diff.value = harness.pendingWrite?.change;
      editingIndex.value = -1;
    } else {
      prompt.value = "";
    }
    harness.prepareDialogueHistory(messages.value);
    messages.value.push({ role: "user", text });
    persist();
    phase.value = "thinking";
    await nextTick();
    scrollConversation();
    await props.prepare();
    signal.throwIfAborted();
    activeContext.value={...((props.metadata||{}) as Record<string,unknown>)};
    harness.setCurrentNote(props.noteId);
    const answersBefore=messages.value.filter(item=>item.role==='assistant').length;
    await harness.run(text, profile, signal, activeContext.value);
    if(!signal.aborted&&messages.value.filter(item=>item.role==='assistant').length===answersBefore)
      problem.value=tr('模型没有返回答复，请重试。若工具调用失败，请检查上方提示。','The model returned no answer. Retry, or check any tool error above.');
  } catch (error) {
    if (!disposed && !signal.aborted)
      problem.value =
        error instanceof Error && error.message === "aiWriteUncertain"
          ? tr(
              "保存结果尚未确认，请先核对或重试保存。",
              "The save result is uncertain. Check the result or retry the save first.",
            )
          : errorMessage(error);
  } finally {
    persist();
    busy.value = false;
    phase.value = "";
    controller.value = undefined;
  }
}
function send() {
  void runText(prompt.value);
}
function editMessage(index: number) {
  if (busy.value || pendingSave.value || pendingMCP.value || messages.value[index]?.role !== "user")
    return;
  editingIndex.value = index;
  editDraft.value = messages.value[index].text;
}
function submitEdit(index: number) {
  if (editingIndex.value !== index) return;
  void runText(editDraft.value, index);
}
function resend(index: number) {
  const text = messages.value[index]?.text;
  if (text) void runText(text, index);
}
function keydown(event: KeyboardEvent) {
  if (event.key !== "Enter" || event.isComposing || event.keyCode === 229)
    return;
  event.preventDefault();
  if (event.altKey) {
    const input = event.target as HTMLTextAreaElement,
      start = input.selectionStart,
      end = input.selectionEnd;
    prompt.value =
      prompt.value.slice(0, start) + "\n" + prompt.value.slice(end);
    void nextTick(() => input.setSelectionRange(start + 1, start + 1));
    return;
  }
  void send();
}
async function recoverSave(retry: boolean) {
  if (busy.value) return;
  busy.value = true;
  problem.value = "";
  const { signal } = controller.value = new AbortController();
  try {
    await harness.recoverWrite(retry, signal);
    lastSaved.value = harness.changes.at(-1);
    if (diff.value) diff.value = { ...diff.value };
  } catch (error) {
    if (!signal.aborted)
      problem.value =
        error instanceof Error && error.message === "aiWriteUncertain"
          ? tr(
              "尚未确认保存成功，可重试同一保存请求。",
              "The save is still unconfirmed. You can retry the same save request.",
            )
          : errorMessage(error);
  } finally {
    persist();
    busy.value = false;
    controller.value = undefined;
  }
}
async function undo() {
  const change = harness.changes.at(-1);
  if (!change?.saved || busy.value) return;
  busy.value = true;
  problem.value = "";
  try {
    await props.prepare();
    const latest = await client.request("/web/document", {
      noteId: change.saved.Note.NoteId,
    });
    if (latest.Note.Usn !== change.saved.Note.Usn)
      throw new Error("aiNoteChanged");
    const before = change.before;
    await props.save(
      {
        noteId: before.Note.NoteId,
        notebookId: before.Note.NotebookId,
        title: before.Note.Title,
        content: before.Content,
        tags: before.Note.Tags.join(","),
        isMarkdown: before.Note.IsMarkdown,
        usn: latest.Note.Usn,
        blockExternalMedia: true,
      },
      new AbortController().signal,
      client.request,
    );
    harness.changes.pop();
    harness.invalidate(before.Note.NoteId);
    await props.changed(before.Note.NoteId);
    diff.value = undefined;
    lastSaved.value = harness.changes.at(-1);
    persist();
  } catch (error) {
    problem.value = errorMessage(error);
  } finally {
    busy.value = false;
  }
}
onBeforeUnmount(() => {
  savePosition();cancelPanelAnimation();
  endDrag?.();window.removeEventListener('resize',clampPosition);
  disposed = true;
  stop();
  persist();
  client.close();
});
</script>

<template>
  <aside class="web-ai">
    <Teleport to="body">
    <Transition :css="false" appear @enter="enterPanel" @leave="leavePanel" @enter-cancelled="cancelPanelAnimation" @leave-cancelled="cancelPanelAnimation">
    <section v-if="expanded" ref="floating" class="web-ai-panel floating-ai" role="dialog" aria-modal="false" :aria-label="tr('AI 助手', 'AI assistant')" :style="{left:position.x+'px',top:position.y+'px'}">
      <div class="divider" @pointerdown="startDrag">
        <strong>{{tr('AI 助手','AI assistant')}}</strong><span class="current-context" :title="contextLabel">{{contextLabel}}</span>
        <button type="button" class="session-action" :disabled="loadingConversation" :title="tr('新建会话','New conversation')" :aria-label="tr('新建会话','New conversation')" @click="createSession"><UiIcon name="plus" /></button>
        <button type="button" class="session-action" :disabled="loadingConversation" :title="tr('会话列表','Conversation list')" :aria-label="tr('会话列表','Conversation list')" @click.stop="sessionMenu=!sessionMenu"><UiIcon name="menu" /></button>
        <button
          class="close"
          :aria-label="tr('收起', 'Close')"
          @click="collapse"
        >
          <UiIcon name="close" />
        </button>
      </div>
      <div v-if="sessionMenu" class="session-menu">
        <div class="session-menu-title">{{tr('会话','Conversations')}}</div>
        <div v-for="item in sessions" :key="item.id" class="session-row" :class="{active:item.id===activeSessionId}">
          <button type="button" class="session-select" @click="switchSession(item.id)"><strong>{{item.title}}</strong><small>{{item.noteId ? item.noteTitle || tr('笔记不可用','Note unavailable') : tr('未关联笔记','No linked note')}}</small></button>
          <button type="button" class="session-delete" :aria-label="tr('删除会话','Delete conversation')" :title="tr('删除会话','Delete conversation')" @click="removeSession(item.id)"><UiIcon name="close" /></button>
        </div>
      </div>
      <div class="conversation-container">
      <p v-if="loadingConversation" class="conversation-loading" role="status">
        <span class="working-spinner" aria-hidden="true"></span>
        {{ tr('正在加载…', 'Loading…') }}
      </p>
      <div v-show="!loadingConversation" ref="conversation" class="conversation" aria-live="polite" @scroll.passive="trackConversationScroll">
        <RouterLink v-if="!loadingConversation && !profiles.length && !busy" to="/user/account">{{
          tr("前往账号配置 AI 模型", "Configure an AI model in Account")
        }}</RouterLink>
        <article
          v-for="(item, index) in messages"
          :key="index"
          :class="item.role"
        >
          <div v-if="item.role === 'user'" class="message-actions">
            <button
              type="button"
              :disabled="busy || pendingSave || pendingMCP"
              :aria-label="tr('编辑消息', 'Edit message')"
              :title="tr('编辑消息', 'Edit message')"
              @click="editMessage(index)"
            >
              <UiIcon name="edit" />
            </button>
            <button
              type="button"
              :disabled="busy || pendingSave || pendingMCP"
              :aria-label="tr('重发消息', 'Resend message')"
              :title="tr('重发消息', 'Resend message')"
              @click="resend(index)"
            >
              <UiIcon name="refresh" />
            </button>
          </div>
          <div v-if="editingIndex === index" class="message-edit">
            <textarea
              v-model="editDraft"
              :aria-label="tr('编辑已发送消息', 'Edit sent message')"
              :disabled="busy"
            />
            <div>
              <button type="button" @click="editingIndex = -1">
                {{ tr("取消", "Cancel") }}
              </button>
              <button
                type="button"
                :disabled="busy || !editDraft.trim()"
                @click="submitEdit(index)"
              >
                {{ tr("发送修改", "Send edit") }}
              </button>
            </div>
          </div>
          <pre v-else>{{ item.text }}</pre>
        </article>
        <pre v-if="streaming">{{ streaming }}</pre>
        <div v-if="permission" class="permission">
          <p>
            {{
              tr(
                permission.retry?"MCP 调用失败，是否重试？":permission.description.startsWith('private:') ? "允许 AI 本次读取私有笔记？" : permission.always ? "允许执行此操作？" : "允许读取以下内容？",
                permission.retry?"MCP call failed. Retry?":permission.description.startsWith('private:')
                  ? "Allow AI to read this private note now?"
                  : permission.always
                  ? "Allow this operation?"
                  : "Allow reading this content?",
              )
            }}
          </p>
          <pre>{{ permissionLabel(permission.description) }}</pre>
          <label v-if="!permission.always" class="remember-permission"><input v-model="remember" type="checkbox" /><span>{{tr("在本次对话中都允许", "Allow for this conversation")}}</span></label>
          <button @click="permissionAnswer(false)">
            {{ permission.retry?tr('取消','Cancel'):tr("拒绝", "Deny") }}</button
          ><button @click="permissionAnswer(true)">
            {{ permission.retry?tr('重试','Retry'):tr("允许", "Allow") }}
          </button>
        </div>
        <div v-if="diff && (reviewing || pendingSave)" class="changes">
          <strong>{{ tr("修改差异", "Changes") }}</strong>
          <small v-if="diff.saved">{{ tr("已保存", "Saved") }}</small>
          <div
            v-for="field in ['title', 'content', 'tags'] as const"
            :key="field"
          >
            <details
              v-if="
                JSON.stringify(
                  field === 'content'
                    ? diff.before.Content
                    : field === 'title'
                      ? diff.before.Note.Title
                      : diff.before.Note.Tags,
                ) !== JSON.stringify(diff.after[field])
              "
              open
            >
              <summary>
                {{
                  field === "title"
                    ? tr("标题", "Title")
                    : field === "content"
                      ? tr("正文", "Content")
                      : tr("标签", "Tags")
                }}
              </summary>
              <div class="diff">
                <pre>{{
                  field === "content"
                    ? diff.before.Content
                    : field === "title"
                      ? diff.before.Note.Title
                      : diff.before.Note.Tags.join(", ")
                }}</pre>
                <pre>{{
                  Array.isArray(diff.after[field])
                    ? (diff.after[field] as string[]).join(", ")
                    : diff.after[field]
                }}</pre>
              </div>
            </details>
          </div>
          <div v-if="reviewing">
            <button @click="reviewAnswer(false)">
              {{ tr("拒绝", "Reject") }}</button
            ><button @click="reviewAnswer(true)">
              {{ tr("接受并保存", "Accept and save") }}
            </button>
          </div>
        </div>
        <p v-if="problem" role="alert" class="error">{{ problem }}</p>
        <div v-if="noteSwitchPrompt" class="permission session-switch"><p>{{tr('当前笔记已切换，如何处理当前会话？','The current note changed. What should happen to this conversation?')}}</p><button type="button" @click="acceptNoteSwitch(false)">{{tr('切换当前会话','Use this note in current conversation')}}</button><button type="button" @click="acceptNoteSwitch(true)">{{tr('新建会话','Start a new conversation')}}</button></div>
        <div v-if="pendingMCP&&!busy" class="permission"><p>{{tr('MCP 调用结果尚未确认，已停止后续外部调用。','The MCP result is unconfirmed. Further external calls are paused.')}}</p><small>{{harness.pendingMCP?.id}}</small><button type="button" @click="recoverMCP()">{{tr('查询调用结果','Check call result')}}</button><button type="button" @click="recoverMCP(true)">{{tr('已核对外部结果','I checked the external result')}}</button></div>
        <div v-if="pendingSave && !busy" class="permission">
          <button @click="recoverSave(false)">
            {{ tr("核对保存结果", "Check save result") }}
          </button>
          <button @click="recoverSave(true)">
            {{ tr("重试保存", "Retry save") }}
          </button>
          <button
            @click="
              harness.discardPending();
              problem = '';
            "
          >
            {{ tr("放弃重试", "Discard retry") }}
          </button>
        </div>
      </div>
      <button v-if="!loadingConversation && !followConversation" type="button" class="jump-to-latest" :aria-label="tr('跳到最新消息', 'Jump to latest message')" :title="tr('跳到最新消息', 'Jump to latest message')" @click="jumpToLatest"><UiIcon name="arrow-down"/></button>
      </div>
      <div v-if="busy" class="status">
        <span v-if="!permission && !reviewing" class="working-spinner" aria-hidden="true"></span>
        <span role="status">{{ permission ? tr('等待确认…', 'Waiting for approval…') : reviewing ? tr('等待确认修改…', 'Waiting for change approval…') : phaseText || tr('正在处理…', 'Working…') }}</span>
        <button
          v-if="controller"
          type="button"
          class="stop-operation"
          :title="tr('停止', 'Stop')"
          :aria-label="tr('停止当前 AI 操作', 'Stop current AI operation')"
          @click="stop"
        ><UiIcon name="stop" filled /></button>
      </div>
      <form @submit.prevent="send">
        <textarea
          v-model="prompt"
          :disabled="loadingConversation || busy || !profiles.length || pendingSave || pendingMCP"
          :aria-label="tr('给 AI 的消息', 'Message to AI')"
          @keydown="keydown"
        />
        <div class="options">
          <select
            v-model="selected"
            :disabled="loadingConversation || busy || pendingSave || pendingMCP"
            :aria-label="tr('模型', 'Model')"
            @change="persist"
          >
            <option
              v-for="profile in profiles"
              :key="profile.id"
              :value="profile.id"
            >
              {{ profile.label }} · {{ profile.model }}
            </option>
          </select>
          <select v-model="mode" :disabled="loadingConversation" :aria-label="tr('授权', 'Authorization')" @change="persist">
            <option value="ask">{{ tr("每次询问", "Ask each time") }}</option>
            <option value="read">{{ tr("授权只读", "Allow reading") }}</option>
            <option value="full">{{ tr("完全授权", "Full access") }}</option>
          </select>
          <button v-if="lastSaved?.saved && !busy" type="button" @click="undo">
            {{ tr("撤销修改", "Undo change") }}
          </button>
          <button v-if="mcpServices.length" type="button" class="mcp-link" :aria-label="tr('MCP 详情','MCP details')" @click="mcpOpen=true">MCP</button>
        </div>
      </form>
      <DialogRoot :open="mcpOpen" @update:open="mcpOpen=$event">
        <DialogPortal>
          <DialogOverlay class="dialog-overlay"/>
          <DialogContent class="mcp-dialog dialog-surface" :aria-label="tr('MCP 详情','MCP details')">
            <DialogTitle as-child><h2>{{tr('MCP 详情','MCP details')}}</h2></DialogTitle>
            <p class="muted">{{tr('选择本次对话可使用的服务和工具。','Select the services and tools available to this conversation.')}}</p>
            <section v-for="connection in mcpServices" :key="connection.service.id" class="mcp-service">
              <label class="mcp-choice"><input type="checkbox" :checked="!mcpDisabled.includes(connection.service.id)" :disabled="busy" @change="toggleMCPService(connection.service.id)"><strong>{{connection.service.name}}</strong><small>{{connection.service.mode==='public'?tr('公共身份','Shared identity'):tr('个人身份','Personal identity')}}</small></label>
              <p v-if="connection.service.description" class="muted">{{connection.service.description}}</p>
              <div v-for="tool in mcpTools.filter(t=>t.serviceId===connection.service.id)" :key="tool.name" class="mcp-tool">
                <label class="mcp-choice"><input type="checkbox" :disabled="busy||mcpDisabled.includes(connection.service.id)" :checked="!mcpDisabledTools.includes(`${tool.serviceId}:${tool.name}`)" @change="toggleMCPTool(tool)"><span>{{tool.name}}</span><small>{{tool.risk==='read'?tr('已确认只读','Verified read-only'):tr('每次确认','Confirm each call')}}</small></label>
                <p v-if="tool.description" class="muted">{{tool.description}}</p>
              </div>
            </section>
            <p v-if="!mcpTools.length&&!mcpLoading&&!mcpProblem" class="muted">{{tr('暂无可用工具。公共服务请由管理员测试连接并批准工具。','No tools are available. Ask the administrator to test public services and approve their tools.')}}</p>
            <p v-if="mcpProblem" role="alert" class="error">{{mcpProblem}}</p>
            <footer class="mcp-dialog-actions"><button v-if="mcpTools.length<mcpTotal||mcpProblem" type="button" :disabled="busy||mcpLoading" @click="loadMCPTools().catch(()=>{})">{{tr(mcpLoading?'正在加载…':'更多工具',mcpLoading?'Loading…':'More tools')}}</button><button type="button" @click="mcpOpen=false">{{tr('关闭','Close')}}</button></footer>
          </DialogContent>
        </DialogPortal>
      </DialogRoot>
    </section>
    </Transition>
    </Teleport>
  </aside>
</template>

<style scoped>
.web-ai {
  display: contents;
}
.web-ai-panel {
  display: flex;
  flex-direction: column;
  min-height: 300px;
  font-size: 13px;
  line-height: 1.35;
}
.floating-ai{position:fixed;z-index:15;width:min(640px,calc(100vw - 16px));height:min(680px,calc(100dvh - 32px));min-width:min(320px,calc(100vw - 16px));max-width:calc(100vw - 16px);max-height:calc(100dvh - 16px);resize:both;overflow:hidden;background:var(--surface);color:var(--text);border:1px solid var(--border);border-radius:var(--radius-lg);box-shadow:var(--shadow-3)}
.divider {
  border-bottom: 1px solid var(--border-strong);
  display: flex;
  align-items:center;
  gap:10px;
  padding:10px;
  cursor:move;
  touch-action:none;
  flex-shrink: 0;
}
.session-action { margin-left: 4px; padding: 2px; border: 0; background: transparent; color: inherit; cursor: pointer; }
.session-action:first-of-type { margin-left: auto; }
.session-menu { position: absolute; z-index: 5; top: 42px; right: 8px; width: min(330px, calc(100% - 16px)); max-height: 300px; overflow: auto; padding: 6px; background: var(--surface); border: 1px solid var(--border-strong); box-shadow: 0 6px 18px #0003; }
.session-menu-title { padding: 4px 6px; color: var(--text-muted); font-size: 11px; }
.session-row { display: flex; align-items: center; gap: 4px; border-top: 1px solid var(--border); }
.session-row.active { background: var(--surface-muted); }
.session-select { flex: 1; min-width: 0; padding: 7px 6px; border: 0; background: transparent; text-align: left; cursor: pointer; }
.session-select strong, .session-select small { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.session-select small { color: var(--text-muted); font-size: 10px; }
.session-delete { padding: 5px; border: 0; background: transparent; color: var(--danger); cursor: pointer; }
.session-switch { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; }
.session-switch p { flex: 1 1 100%; margin: 0; }
.divider strong{flex:none;font-size:13px}
.current-context{min-width:0;flex:1;overflow:hidden;white-space:nowrap;text-overflow:ellipsis;font-size:11px;color:var(--text-muted)}
.close {
  border: 0;
  background: transparent;
  font-size: 20px;
  padding: 0 0.5rem;
}
.conversation-container {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 6rem;
}
.conversation-loading {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin: 0;
  color: var(--text-muted);
}
.jump-to-latest {
  position: absolute;
  right: 16px;
  bottom: 12px;
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: 50%;
  background: var(--surface);
  color: var(--accent-ink);
  box-shadow: var(--shadow-2);
  cursor: pointer;
}
.conversation {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: auto;
  padding: 0.35rem;
}
.conversation article {
  position: relative;
  margin: 0 0 0.35rem;
}
.conversation pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font: inherit;
  margin: 0;
}
.user {
  background: var(--surface-3);
  padding: 0.28rem 0.35rem;
  border-radius: 0.35rem;
}
.user > pre {
  padding-right: 3.2rem;
  min-height: 1.4rem;
}
.message-actions {
  position: absolute;
  top: 0.16rem;
  right: 0.2rem;
  display: flex;
  gap: 0.1rem;
}
.message-actions button {
  border: 0;
  background: transparent;
  color: var(--accent-ink);
  padding: 0.08rem 0.2rem;
  font-size: 14px;
  line-height: 1;
  cursor: pointer;
}
.message-edit textarea {
  height: 3.2rem;
}
.message-edit > div {
  display: flex;
  justify-content: flex-end;
  gap: 0.25rem;
}
form {
  padding: 0.35rem;
  border-top: 1px solid var(--border);
}
textarea {
  box-sizing: border-box;
  width: 100%;
  height: 3.2rem;
  resize: vertical;
}
.options {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  font-size: 11px;
  flex-wrap: wrap;
}
.options select {
  font-size: inherit;
  max-width: 55%;
}
.permission,
.changes {
  border: 1px solid var(--border-strong);
  padding: 0.35rem;
  margin: 0.35rem 0;
}
.permission input {
  width: auto;
}
.permission .remember-permission,.mcp-choice {
  display:flex;
  flex-direction:row;
  align-items:center;
  justify-content:flex-start;
  gap:8px;
  margin:8px 0;
  text-align:left;
}
.permission .remember-permission input,.mcp-choice input {
  flex:none;
  width:auto;
  margin:0;
}
.mcp-link {
  margin-left:auto;
  padding:2px 4px;
  border:0;
  background:transparent;
  color:var(--link);
  font:inherit;
  text-decoration:underline;
  cursor:pointer;
}
.mcp-dialog {width:min(620px,calc(100vw - 32px));max-height:85vh;overflow:auto;padding:20px}
.mcp-dialog h2 {margin:0 0 10px;font-size:16px}
.mcp-dialog p {font-size:12px;line-height:1.5;overflow-wrap:anywhere;margin:6px 0}
.mcp-service {border-top:1px solid var(--border);padding:10px 0}
.mcp-tool {padding-left:22px}
.mcp-choice span,.mcp-choice strong {min-width:0;overflow-wrap:anywhere}
.mcp-choice small {margin-left:auto;color:var(--text-muted);font-size:11px;flex:none}
.mcp-dialog-actions {display:flex;justify-content:flex-end;gap:8px;margin-top:12px}
.diff {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0.35rem;
}
.diff pre:first-child {
  background: var(--danger-soft);
}
.diff pre:last-child {
  background: var(--success-soft);
}
.error {
  color: var(--danger);
}
.status {
  flex: none;
  margin: 0;
  padding: 7px 10px;
  border-top: 1px solid var(--border);
  background: var(--surface);
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--text-muted);
}
.working-spinner {
  width: 12px;
  height: 12px;
  flex: none;
  border: 2px solid var(--border-strong);
  border-top-color: var(--accent-ink);
  border-radius: 50%;
  animation: ai-working 0.8s linear infinite;
}
.stop-operation {
  display: inline-grid;
  place-items: center;
  flex: none;
  margin-left: auto;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 1px solid var(--border-strong);
  border-radius: 4px;
  background: var(--surface);
  color: var(--text);
  cursor: pointer;
}
.stop-operation:hover {
  color: var(--danger);
  border-color: var(--danger);
}
.stop-operation .ui-icon {
  width: 14px;
  height: 14px;
}
@keyframes ai-working { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) {
  .working-spinner { animation: none; }
}
@media (max-width: 700px) {
  .diff {
    grid-template-columns: 1fr;
  }
}
</style>
