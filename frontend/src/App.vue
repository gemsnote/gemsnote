<script setup lang="ts">
import {errorMessage} from './errors'
import {computed,onBeforeUnmount,onMounted,ref,watch} from 'vue'
import {t} from './i18n'
import AppDialog from './components/AppDialog.vue'
import {installLocalizedValidation} from './validation'
import {request} from './api'
import WebAIAssistant from './components/WebAIAssistant.vue'
import {assistantAccount,assistantAvailable,assistantBoot,assistantContext,assistantOpen,setAssistantAccount,prepareAssistant,assistantChanged,saveAssistant} from './globalAssistant'
import {useRoute} from 'vue-router'

const route=useRoute()
const assistantAuthenticated=computed(()=>assistantAvailable.value&&!['/login','/findPassword','/user/activeEmail','/user/updateEmail'].some(path=>route.path.startsWith(path)))
function expireAssistant(){setAssistantAccount(null)}
watch(()=>route.path,path=>{if(path.startsWith('/login'))expireAssistant()})

const syncVisible=ref(false)
const syncRunId=ref(0),cancelling=ref(false),cancelError=ref('')
const syncStage=ref('start')
const syncMode=ref<'full'|'reset'>('full')
const syncCurrent=ref(0)
const syncTotal=ref(0)
const syncPercent=ref(0)
let polling:ReturnType<typeof setTimeout>|undefined
let progressGeneration=0
let awaitingRequest=false
const unsubscribers:Array<()=>void>=[]
const stageText=computed(()=>t(({start:'正在准备同步',checking:'正在连接服务器',resetting:'正在清理本地缓存',notebooks:'正在同步笔记本',notes:'正在同步笔记',tags:'正在同步标签',push:'正在上传本地更改',images:'正在同步图片和附件',done:'同步完成'} as Record<string,string>)[syncStage.value]||'正在完全同步'))
const completedText=computed(()=>syncTotal.value>0?t('已完成 {current} / {total} 项',{current:syncCurrent.value,total:syncTotal.value}):t('已完成 {count} 项',{count:syncCurrent.value}))
const indeterminate=computed(()=>syncTotal.value===0&&syncStage.value!=='done')

function applyProgress(value:any){
 if(value.RunID)syncRunId.value=Number(value.RunID)
 if(value.Mode==='full'||value.Mode==='reset')syncMode.value=value.Mode
 syncStage.value=String(value.Stage||'start')
 syncCurrent.value=Number(value.Current||0)
 syncTotal.value=Number(value.Total||0)
 syncPercent.value=Math.max(0,Math.min(100,Number(value.Percent||0)))
}
function startPolling(){
 const generation=++progressGeneration
 clearTimeout(polling)
 const poll=async()=>{
  try{
   const value=await request('/web/syncProgress')
   // An old idle snapshot must not close a newly requested sync or reset
   // its mode. The owning HTTP request is authoritative for completion.
   if(generation===progressGeneration&&syncVisible.value&&value.Running&&value.Mode===syncMode.value)applyProgress(value)
  }catch{/* The sync request reports failures; a transient poll must not hide it. */}
  if(generation===progressGeneration&&syncVisible.value)polling=setTimeout(poll,500)
 }
 polling=setTimeout(poll,100)
}
function showSyncProgress(event:any){
 const requested=!!event?.detail
 const value=event?.detail||event||{}
 if(requested&&value.Mode==='reset')assistantOpen.value=false
 // Only an explicit UI action opens the modal. Late native events from an
 // already completed request must not reopen it (nor should auto-sync).
 if(!requested&&!syncVisible.value)return
 if(!requested&&value.Running===false)return
 if(!requested&&syncVisible.value&&value.Mode&&value.Mode!==syncMode.value)return
 const opening=!syncVisible.value
 if(requested){awaitingRequest=true;syncRunId.value=0;cancelling.value=false;cancelError.value=''}
 applyProgress(value)
 syncVisible.value=true
 if(opening||requested)startPolling()
}
async function cancelSync(){
 if(cancelling.value||!syncRunId.value)return
 cancelling.value=true;cancelError.value=''
 try{
  await request('/web/cancelSync',{runId:syncRunId.value})
  // The owning full/reset request closes the dialog only after all writers stop.
 }catch(e){cancelError.value=errorMessage(e);cancelling.value=false}
}
function finishSync(){
 syncVisible.value=false
 awaitingRequest=false
 progressGeneration++
 clearTimeout(polling)
}
function finishNativeSync(){if(!awaitingRequest)finishSync()}
function finishWindowSync(event:any){const value=event?.detail||event||{};if(value.Full||value.Ok===false)finishSync()}

onMounted(()=>{
 window.addEventListener('session-expired',expireAssistant)
 unsubscribers.push(installLocalizedValidation())
 window.addEventListener('sync-progress',showSyncProgress as EventListener)
 window.addEventListener('sync-result',finishWindowSync as EventListener)
 const wails=(window as any).runtime
 if(wails?.EventsOn){
  const offProgress=wails.EventsOn('sync-progress',showSyncProgress)
  const offFinished=wails.EventsOn('sync-finished',finishNativeSync)
  if(typeof offProgress==='function')unsubscribers.push(offProgress)
  if(typeof offFinished==='function')unsubscribers.push(offFinished)
 }
})
onBeforeUnmount(()=>{
 window.removeEventListener('session-expired',expireAssistant)
 finishSync()
 window.removeEventListener('sync-progress',showSyncProgress as EventListener)
 window.removeEventListener('sync-result',finishWindowSync as EventListener)
 unsubscribers.splice(0).forEach(unsubscribe=>unsubscribe())
})
</script>

<template>
 <RouterView />
 <WebAIAssistant v-if="assistantAuthenticated" :key="assistantAccount" v-model:open="assistantOpen" :note-id="assistantContext.id||''" :account-id="assistantAccount" :mcp-configured="assistantBoot.MCP?.Configured===true" :mcp-probe-supported="assistantBoot.Desktop&&assistantBoot.MCP?.ProbeSupported===true" :metadata="assistantContext" :prepare="prepareAssistant" :changed="assistantChanged" :save="saveAssistant"/>
 <AppDialog />
 <section v-if="syncVisible" class="sync-progress-backdrop" aria-live="polite">
  <div class="sync-progress-dialog" role="dialog" aria-modal="true" :aria-label="t(syncMode==='reset'?'重新同步':'完全同步')">
   <h2>{{t(syncMode==='reset'?'重新同步':'完全同步')}}</h2>
   <p>{{cancelling?t('正在取消同步…'):stageText}}</p>
   <progress :value="indeterminate?undefined:syncPercent" max="100"></progress>
   <small v-if="syncCurrent>0||syncTotal>0" class="sync-completed">{{completedText}}</small>
   <p v-if="syncMode==='reset'" class="muted">{{t('取消后保留已下载的数据；已清理的本地缓存不会恢复。')}}</p>
   <p v-if="cancelError" role="alert" class="error">{{cancelError}}</p>
   <div class="choice-dialog-actions"><button :disabled="cancelling||!syncRunId" @click="cancelSync">{{t(cancelling?'正在取消同步…':'取消同步')}}</button></div>
  </div>
 </section>
</template>
