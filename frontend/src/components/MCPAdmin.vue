<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref,computed,nextTick,watch} from 'vue'
import {captureAIClient} from '../ai'
import {language,formatDate} from '../i18n'
import {errorMessage} from '../errors'
import { DialogContent, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import UiIcon from './UiIcon.vue'
import PaginationBar from './PaginationBar.vue'
import type {MCPService,MCPTool,MCPPolicy} from '../mcp'
import MCPDiscovery from './MCPDiscovery.vue'
import type {MCPRecommendation} from '../mcpDiscovery'
const props=defineProps<{active?:boolean;discoveryEnabled?:boolean}>()
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const client=captureAIClient(),rows=ref<MCPService[]>([]),draft=ref<MCPService>(),credential=ref(''),clearCredential=ref(false),busy=ref(false),problem=ref(''),notice=ref(''),tools=ref<MCPTool[]>([]),policies=ref<MCPPolicy[]>([])
const search=ref(''),modeFilter=ref(''),authFilter=ref(''),statusFilter=ref(''),listPage=ref(1)
const pageSize=20
function serviceStatus(service:MCPService){
 if(service.lastCheckStatus==='unavailable')return 'failed'
 if(service.lastCheckStatus!=='connected')return 'pending'
 return service.enabled?'enabled':'disabled'
}
function statusLabel(status:string){return ({pending:tr('待测试','Pending test'),failed:tr('测试失败','Test failed'),enabled:tr('启用','Enabled'),disabled:tr('停用','Disabled')} as Record<string,string>)[status]}
const filteredRows=computed(()=>{
 const query=search.value.trim().toLowerCase()
 return rows.value.filter(s=>(!query||[s.name,s.description,s.endpoint||''].some(value=>value.toLowerCase().includes(query)))&&(!modeFilter.value||s.mode===modeFilter.value)&&(!authFilter.value||s.auth===authFilter.value)&&(!statusFilter.value||serviceStatus(s)===statusFilter.value))
})
const pageCount=computed(()=>Math.max(1,Math.ceil(filteredRows.value.length/pageSize)))
const pageRows=computed(()=>filteredRows.value.slice((listPage.value-1)*pageSize,listPage.value*pageSize))
watch([search,modeFilter,authFilter,statusFilter],()=>{listPage.value=1})
watch(pageCount,count=>{listPage.value=Math.min(listPage.value,count)})
const hasFilters=computed(()=>!!(search.value||modeFilter.value||authFilter.value||statusFilter.value))
function resetFilters(){search.value='';modeFilter.value='';authFilter.value='';statusFilter.value='';listPage.value=1}
const savedConfig=ref(''),savedConnection=ref(''),restrictTools=ref(false),newToolName=ref('')
const discoveryOpen=ref(false),discoveryActive=ref(false),deleteConfirm=ref(false)
const testToken=ref(''),testedSignature=ref(''),discoveryDraft=ref(false)
function testSignature(){return draft.value?JSON.stringify([draft.value.id,draft.value.version,connectionSignature(draft.value),draft.value.timeoutSeconds,credential.value,clearCredential.value]):''}
const testPassed=computed(()=>!!draft.value&&(testToken.value?testedSignature.value===testSignature():!connectionDirty.value&&draft.value.lastCheckStatus==='connected'))
watch(testSignature,()=>{if(draft.value&&!testPassed.value)draft.value.enabled=false})
const savedPolicies=ref(''),leaveMessage=ref('')
let leaveResolve:((accepted:boolean)=>void)|undefined
let leavePromise:Promise<boolean>|undefined
function policySignature(){return JSON.stringify([policies.value,restrictTools.value])}
const hasUnsavedChanges=computed(()=>!!draft.value&&(dirty.value||policySignature()!==savedPolicies.value||!!newToolName.value.trim()))
function confirmNavigation(message:string):Promise<boolean>|undefined{
 if(!draft.value||props.active===false)return undefined
 if(leavePromise)return leavePromise
 leaveMessage.value=message
 leavePromise=new Promise(resolve=>{leaveResolve=resolve});return leavePromise
}
function resolveNavigation(accepted:boolean){leaveMessage.value='';const resolve=leaveResolve;leaveResolve=undefined;leavePromise=undefined;resolve?.(accepted)}
defineExpose({hasUnsavedChanges,confirmNavigation})
async function startDiscovery(){discoveryActive.value=false;await nextTick();discoveryActive.value=true;discoveryOpen.value=true}
async function backToDiscovery(){if(hasUnsavedChanges.value&&!await confirmNavigation(tr('有未保存的更改，返回后将丢失。仍要返回选择 MCP 吗？','Unsaved changes will be lost. Return to the MCP choices?')))return;closeEditor();discoveryOpen.value=true}
async function acceptRecommendation(value:MCPRecommendation){
 discoveryOpen.value=false
 await nextTick()
 await edit()
 if(!draft.value||value.access==='oauth')return
 discoveryDraft.value=true
 // Only copy reviewed form fields. AI cannot supply credentials, IDs,
 // enabled flags, tool policies or service quotas.
 Object.assign(draft.value,{name:value.name,description:value.description,endpoint:value.endpoint,mode:value.mode,auth:value.auth,header:value.header,credentialLabel:value.credentialLabel,credentialHelp:value.credentialHelp})
 if(value.preview){
  tools.value=value.preview.Tools
  testToken.value=value.preview.TestToken
  testedSignature.value=testSignature()
  policies.value=tools.value.map(tool=>({name:tool.name,allowed:false,risk:'unknown',schemaDigest:tool.schemaDigest}))
  notice.value=tr('连接成功。请确认工具策略后保存。','Connected. Review tool policies and save.')
 }else{
  notice.value=tr('已填入推荐配置。测试连接后可设置工具策略。','The recommended configuration is ready. Test the connection to review tool policies.')
 }
}
function signature(s:MCPService){return JSON.stringify([s.name,s.description,s.mode,s.endpoint,s.auth,s.auth==='header'?s.header:'',s.credentialLabel,s.credentialHelp,s.enabled,s.timeoutSeconds||0,s.concurrency||0,s.dailyCalls||0])}
function connectionSignature(s:MCPService){return JSON.stringify([s.mode,s.endpoint,s.auth,s.auth==='header'?s.header:''])}
const dirty=computed(()=>!!draft.value&&(signature(draft.value)!==savedConfig.value||!!credential.value||clearCredential.value))
const connectionDirty=computed(()=>!!draft.value&&(connectionSignature(draft.value)!==savedConnection.value||!!credential.value||clearCredential.value))
function checkLabel(status?:string){return ({unchecked:tr('待测试','Pending test'),connected:tr('连接成功','Connected'),unavailable:tr('连接失败','Connection failed'),'configuration-valid':tr('配置有效，待用户认证','Configuration valid; awaiting user authentication')} as Record<string,string>)[status||'unchecked']||tr('尚未检查','Not checked')}
function acceptService(s:MCPService){draft.value={...s,timeoutSeconds:s.timeoutSeconds??0,concurrency:s.concurrency??0,dailyCalls:s.dailyCalls??0,lastCheckStatus:s.lastCheckStatus||'unchecked'};savedConfig.value=signature(draft.value);savedConnection.value=connectionSignature(draft.value)}
async function details(preserveChanges=false){
 if(!draft.value?.id)return
 const result=await client.request(`/admin/mcp/services/${draft.value.id}/tools`)
 const previous=preserveChanges?policies.value:result.Policies||[]
 acceptService(result.Service);tools.value=result.Tools||[]
 if(draft.value?.mode==='personal'){
  policies.value=previous.filter((p:MCPPolicy)=>p.name!=='*')
  if(!preserveChanges)restrictTools.value=(result.Policies||[]).some((p:MCPPolicy)=>p.name==='*'&&!p.allowed)
 }else{
  policies.value=tools.value.map(t=>{
   const p=previous.find((p:MCPPolicy)=>p.name===t.name&&p.schemaDigest===t.schemaDigest)
   return p?{...p}:{name:t.name,allowed:false,risk:'unknown',schemaDigest:t.schemaDigest}
  })
 }
 if(!preserveChanges)savedPolicies.value=policySignature()
}
function addPersonalRule(){const name=newToolName.value.trim();if(!name||name==='*'||policies.value.some(p=>p.name===name)){problem.value=tr('请输入不同的完整工具名。','Enter a unique, exact tool name.');return}if(policies.value.length>=255){problem.value=tr('最多配置 255 个工具名。','At most 255 tool names can be configured.');return}policies.value.push({name,allowed:true,risk:'unknown',schemaDigest:''});newToolName.value='';problem.value=''}
async function load(){rows.value=(await client.request('/admin/mcp/services')).Services}
onMounted(()=>load().catch(e=>problem.value=errorMessage(e)));onBeforeUnmount(()=>{resolveNavigation(false);credential.value='';client.close()})
async function edit(s?:MCPService){
 if(busy.value)return
 problem.value='';notice.value='';credential.value='';clearCredential.value=false;tools.value=[];policies.value=[];testToken.value='';testedSignature.value='';deleteConfirm.value=false;discoveryDraft.value=false
 restrictTools.value=false;newToolName.value=''
 acceptService(s||{id:'',name:'',description:'',mode:'public',endpoint:'',auth:'none',header:'',credentialLabel:'',credentialHelp:'',enabled:false,configured:false,version:0,authVersion:0,credentialVersion:0,policyVersion:0,timeoutSeconds:0,concurrency:0,dailyCalls:0,lastCheckStatus:'unchecked'})
 savedPolicies.value=policySignature()
 if(s){busy.value=true;try{await details()}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
}
async function save(){
 if(!draft.value||busy.value)return
 busy.value=true;problem.value='';notice.value=''
 let configSaved=false
 try{
  const d=draft.value
  const resetPublic=d.mode==='public'&&connectionDirty.value
  if(!d.id||dirty.value){
   const result=await client.request(d.id?`/admin/mcp/services/${d.id}`:'/admin/mcp/services',{...d,header:d.auth==='header'?d.header:'',...(d.mode==='public'&&credential.value?{credential:credential.value}:{}),...(testPassed.value&&testToken.value?{testToken:testToken.value}:{}),clearCredential:clearCredential.value},{method:d.id?'PATCH':'POST'})
   const previewValid=testPassed.value&&!!testToken.value
   credential.value='';clearCredential.value=false;testToken.value='';acceptService(result.Service);configSaved=true
   if(resetPublic&&!previewValid){tools.value=[];policies.value=[]}
  }
  const current=draft.value!
  const personal=current.mode==='personal'
  const rules=personal?policies.value.map(p=>({name:p.name,allowed:p.allowed,risk:'unknown',schemaDigest:''})):policies.value.map(p=>({...p}))
  if(personal&&restrictTools.value)rules.push({name:'*',allowed:false,risk:'unknown',schemaDigest:''})
  const result=await client.request(`/admin/mcp/services/${current.id}/tools`,{version:current.version,policies:rules},{method:'PUT'})
  acceptService(result.Service)
  await load();closeEditor();notice.value=tr('MCP 服务配置和工具策略已保存。','MCP service configuration and tool policies saved.')
 }catch(e){problem.value=configSaved?tr('服务配置已保存，但后续保存未完成，请重试：','Service configuration was saved, but the remaining steps failed. Please retry: ')+errorMessage(e):errorMessage(e)}finally{busy.value=false}
}
async function remove(){
 if(!draft.value?.id||busy.value)return
 const {id,version}=draft.value
 busy.value=true;problem.value=''
 try{await client.request(`/admin/mcp/services/${id}`,{version},{method:'DELETE'});closeEditor();await load()}catch(e){problem.value=errorMessage(e)}finally{busy.value=false;deleteConfirm.value=false}
}
async function test(){
 if(!draft.value||busy.value)return
 const previous=connectionDirty.value?[]:policies.value.map(p=>({...p}))
 busy.value=true;problem.value='';notice.value='';testToken.value='';draft.value.enabled=false
 try{
  const d=draft.value
  const result=await client.request('/admin/mcp/services/preview',{...d,header:d.auth==='header'?d.header:'',...(d.mode==='public'&&credential.value?{credential:credential.value}:{}),...(d.mode==='personal'?{previewCredential:credential.value}:{}),clearCredential:clearCredential.value,publicOnly:discoveryDraft.value})
  tools.value=result.Tools||[];testToken.value=result.TestToken;testedSignature.value=testSignature()
  if(d.mode==='public')policies.value=tools.value.map(t=>previous.find(p=>p.name===t.name&&p.schemaDigest===t.schemaDigest)||{name:t.name,allowed:false,risk:'unknown',schemaDigest:t.schemaDigest})
  notice.value=tr('连接成功。请确认工具策略后保存。','Connected. Review tool policies and save.')
 }catch(e){draft.value!.lastCheckStatus='unavailable';problem.value=errorMessage(e);try{await load()}catch{}}finally{busy.value=false}
}
function closeEditor(){resolveNavigation(false);draft.value=undefined;credential.value='';clearCredential.value=false;testToken.value='';deleteConfirm.value=false}
const selectedToolCount=computed(()=>tools.value.filter(t=>policies.value.some(p=>p.name===t.name&&p.allowed)).length)
const allToolsSelected=computed(()=>tools.value.length>0&&selectedToolCount.value===tools.value.length)
function selectAllTools(event:Event){
 if(busy.value||!testPassed.value)return
 const selected=(event.target as HTMLInputElement).checked
 for(const tool of tools.value)rule(tool).allowed=selected
}
function setSelectedRisk(event:Event){
 const select=event.target as HTMLSelectElement
 const risk=select.value
 if(!busy.value&&testPassed.value&&(risk==='read'||risk==='write'||risk==='unknown')){
  for(const tool of tools.value){const policy=rule(tool);if(policy.allowed)policy.risk=risk}
 }
 select.value=''
}
function rule(t:MCPTool){let p=policies.value.find(p=>p.name===t.name);if(!p){p={name:t.name,allowed:false,risk:'unknown',schemaDigest:t.schemaDigest};policies.value.push(p)}return p}
</script>
<template>
 <section class="card">
  <div class="card-head"><div><h2>{{tr('MCP 服务','MCP services')}}</h2><p class="muted">{{tr('配置公共或个人 MCP 服务，并批准允许调用的工具。','Configure public or personal MCP services and approve the tools they may call.')}}</p></div><div class="mcp-entry-actions"><button v-if="props.discoveryEnabled!==false" type="button" :disabled="busy" @click="startDiscovery">{{tr('MCP 发现','Discover MCP')}}</button><button class="primary" :disabled="busy" @click="edit()">{{tr('添加服务','Add service')}}</button></div></div>
  <div class="filter-bar" role="search" :aria-label="tr('筛选 MCP 服务','Filter MCP services')">
   <label class="search-field"><UiIcon name="search"/><input v-model="search" type="search" :aria-label="tr('搜索 MCP 服务','Search MCP services')" :placeholder="tr('搜索名称、说明或地址','Search name, description or endpoint')"></label>
   <select v-model="modeFilter" :aria-label="tr('筛选类型','Filter by type')"><option value="">{{tr('所有类型','All types')}}</option><option value="public">{{tr('公共服务','Public services')}}</option><option value="personal">{{tr('个人服务','Personal services')}}</option></select>
   <select v-model="authFilter" :aria-label="tr('筛选认证','Filter by authentication')"><option value="">{{tr('所有认证方式','All authentication')}}</option><option value="none">{{tr('无认证','None')}}</option><option value="bearer">Bearer Token</option><option value="header">API Key Header</option></select>
   <select v-model="statusFilter" :aria-label="tr('筛选状态','Filter by status')"><option value="">{{tr('所有状态','All statuses')}}</option><option value="pending">{{tr('待测试','Pending test')}}</option><option value="enabled">{{tr('启用','Enabled')}}</option><option value="disabled">{{tr('停用','Disabled')}}</option><option value="failed">{{tr('测试失败','Test failed')}}</option></select>
   <button type="button" class="filter-reset" :disabled="!hasFilters" @click="resetFilters">{{tr('重置筛选','Reset filters')}}</button>
   <span class="filter-status">{{tr(`共 ${filteredRows.length} 项`,`${filteredRows.length} items`)}}</span>
  </div>
  <table class="mcp-table"><thead><tr><th>{{tr('名称','Name')}}</th><th>{{tr('类型','Type')}}</th><th>{{tr('认证','Authentication')}}</th><th>{{tr('状态','Status')}}</th><th>{{tr('最近检查','Last check')}}</th></tr></thead><tbody><tr v-for="s in pageRows" :key="s.id"><td><button class="row-link" :disabled="busy" @click="edit(s)">{{s.name}}</button></td><td>{{s.mode==='public'?tr('公共','Public'):tr('个人','Personal')}}</td><td>{{s.auth}}</td><td><span class="pill" :class="serviceStatus(s)==='enabled'?'on':serviceStatus(s)==='failed'?'failed':'off'">{{statusLabel(serviceStatus(s))}}</span></td><td>{{checkLabel(s.lastCheckStatus)}}<small v-if="s.lastCheckedAt">{{formatDate(s.lastCheckedAt)}}</small></td></tr></tbody></table>
  <p v-if="!filteredRows.length" class="muted">{{tr('没有匹配的 MCP 服务。','No matching MCP services.')}}</p>
  <PaginationBar class="mcp-pagination" :page="listPage" :page-count="pageCount" :total="filteredRows.length" :label="tr('MCP 服务分页','MCP service pagination')" @update:page="listPage=$event"/>
  <p v-if="problem&&!draft" class="error" role="alert">{{problem}}</p>
  <p v-if="notice&&!draft" role="status">{{notice}}</p>
  <MCPDiscovery v-if="discoveryActive" :open="discoveryOpen&&props.active!==false" :active="props.active" @close="discoveryOpen=false;discoveryActive=false" @selected="acceptRecommendation"/>

  <DialogRoot v-if="draft" :open="props.active!==false" @update:open="value=>{if(!value&&props.active!==false&&!busy&&!leaveMessage)closeEditor()}">
   <DialogPortal>
    <DialogOverlay class="dialog-overlay"/>
    <DialogContent class="mcp-panel dialog-surface" :aria-label="tr('MCP 服务配置','MCP service configuration')">
     <DialogTitle as-child><h2 class="mcp-title">{{tr('MCP 服务配置','MCP service configuration')}}</h2></DialogTitle>
     <form class="mcp-form" @submit.prevent="save">
      <div class="mcp-scroll">
      <fieldset :disabled="busy||!!leaveMessage" class="mcp-fields">
       <section class="mcp-section">
        <h3>{{tr('基本信息','Basics')}}</h3>
        <div class="field-grid">
         <label class="field">{{tr('名称','Name')}}<input v-model="draft.name" required maxlength="120"></label>
         <label class="field">{{tr('类型','Type')}}<select v-model="draft.mode" @change="credential='';clearCredential=false;if(draft.mode==='personal'&&draft.auth==='none')draft.auth='bearer'"><option value="public">{{tr('公共服务：管理员凭据','Public: administrator credential')}}</option><option value="personal">{{tr('个人服务：用户凭据','Personal: user credential')}}</option></select></label>
        </div>
        <label class="field">{{tr('说明','Description')}}<textarea v-model="draft.description" maxlength="2000"/></label>
        <label class="field">{{tr('固定 MCP 地址','Fixed MCP endpoint')}}<input v-model="draft.endpoint" type="url" required maxlength="2048" placeholder="https://mcp.example.com/mcp"></label>
        <p class="field-help">{{tr('支持 HTTP/HTTPS 地址，按系统网络及代理设置连接。仅支持 Streamable HTTP。','HTTP/HTTPS addresses use system networking and proxy settings. Streamable HTTP only.')}}</p>
       </section>

       <section class="mcp-section">
        <h3>{{tr('认证与凭据','Authentication')}}</h3>
        <div class="field-grid">
         <label class="field">{{tr('认证方式','Authentication')}}<select v-model="draft.auth" @change="credential='';clearCredential=false"><option v-if="draft.mode==='public'" value="none">{{tr('无认证','None')}}</option><option value="bearer">Bearer Token</option><option value="header">API Key Header</option></select></label>
         <label v-if="draft.auth==='header'" class="field">{{tr('请求头名称','Header name')}}<input v-model="draft.header" required placeholder="X-API-Key" maxlength="80"></label>
        </div>
        <template v-if="draft.mode==='public'&&draft.auth!=='none'">
         <label class="field">{{tr('公共凭据（不回显，留空保留）','Public credential (never displayed; leave empty to retain)')}}<input v-model="credential" type="password" autocomplete="new-password" maxlength="16384"></label>
         <label class="check-row"><input v-model="clearCredential" type="checkbox">{{tr('清除公共凭据（需同时停用）','Clear public credential (also disable service)')}}</label>
        </template>
        <template v-if="draft.mode==='personal'">
         <label class="field">{{tr('临时测试凭据（不会保存）','Temporary test credential (not saved)')}}<input v-model="credential" type="password" autocomplete="new-password"></label>
         <div class="field-grid">
          <label class="field">{{tr('凭据字段名称','Credential field label')}}<input v-model="draft.credentialLabel" maxlength="120"></label>
          <label class="field">{{tr('凭据获取说明','Credential instructions')}}<input v-model="draft.credentialHelp" maxlength="2000"></label>
         </div>
         <p class="field-help">{{tr('每位用户在自己的账号中使用此处描述的名称填写凭据。','Each user supplies the credential in their own account using this label.')}}</p>
        </template>
        <label class="check-row"><input v-model="draft.enabled" type="checkbox" :disabled="!testPassed">{{tr('全局启用','Globally enabled')}}</label>
       </section>

       <section class="mcp-section">
        <h3>{{tr('服务限额','Service limits')}}</h3>
        <div class="field-grid three">
         <label class="field">{{tr('调用超时（秒）','Call timeout (seconds)')}}<input v-model.number="draft.timeoutSeconds" type="number" min="0" max="30" step="1" required></label>
         <label class="field">{{tr('服务并发上限','Service concurrency limit')}}<input v-model.number="draft.concurrency" type="number" min="0" max="128" step="1" required></label>
         <label class="field">{{tr('每日调用上限','Daily call limit')}}<input v-model.number="draft.dailyCalls" type="number" min="0" max="1000000" step="1" required></label>
        </div>
        <p class="field-help">{{tr('0 表示继承部署默认值。超时可设为 5–30 秒；实际额度不会超过部署者设置的上限。','0 inherits deployment defaults. Timeout accepts 5–30 seconds. Effective quotas cannot exceed operator limits.')}}</p>
       </section>

       <section class="mcp-section">
        <h3>{{tr('连接与工具','Connection and tools')}}</h3>
        <div class="status-row"><span class="pill" :class="draft.lastCheckStatus==='connected'?'on':'off'">{{testPassed?tr('连接成功','Connected'):draft.lastCheckStatus==='unavailable'?tr('连接失败','Connection failed'):tr('待测试','Pending test')}}</span><small v-if="draft.lastCheckedAt">{{formatDate(draft.lastCheckedAt)}}</small><button type="button" class="small-button" :disabled="busy" @click="test">{{tr('测试连接／刷新工具','Test connection / refresh tools')}}</button></div>
        <p v-if="!testPassed" class="field-help">{{tr('通过连接测试后才能启用；预检不会保存配置。','Pass the connection test before enabling. Preview does not save the configuration.')}}</p>
        <p v-if="connectionDirty&&draft.mode==='public'" class="field-help">{{tr('连接地址或凭据已修改；需要重新测试连接并选择允许的工具。','The connection or credential has changed. Test the connection again and select the permitted tools.')}}</p>
        <p v-if="draft.mode==='personal'" class="field-help">{{tr('每个用户以自己的凭据发现工具。未分类工具始终逐次确认。','Each user discovers tools using their own credential. Unclassified tools always require confirmation.')}}</p>
        <template v-if="draft.mode==='personal'">
         <label class="check-row"><input v-model="restrictTools" type="checkbox" :disabled="busy">{{tr('仅允许下列勾选的工具','Allow only the checked tools below')}}</label>
         <p class="field-help">{{tr('未开启时允许用户发现的所有工具，明确禁用的名称除外。工具名必须完整匹配，不支持通配符。','Otherwise allow discovered tools except explicitly denied names. Names must match exactly; no wildcards.')}}</p>
         <div class="tool-add"><input v-model="newToolName" :disabled="busy" maxlength="128" :aria-label="tr('完整工具名','Exact tool name')" :placeholder="tr('完整工具名','Exact tool name')" @keydown.enter.prevent="addPersonalRule"><button type="button" :disabled="busy" @click="addPersonalRule">{{tr('添加工具规则','Add tool rule')}}</button></div>
         <ul class="tool-rules"><li v-for="p in policies" :key="p.name"><label class="check-row"><input v-model="p.allowed" type="checkbox" :disabled="busy">{{p.name}}</label><button type="button" class="small-button" :disabled="busy" @click="policies=policies.filter(item=>item.name!==p.name)">{{tr('移除规则','Remove rule')}}</button></li></ul>
        </template>
        <template v-else>
         <div v-if="tools.length" class="tool-bulk">
          <label class="check-row"><input type="checkbox" :checked="allToolsSelected" :indeterminate="selectedToolCount>0&&!allToolsSelected" :disabled="busy||!testPassed" @change="selectAllTools">{{tr('全选','Select all')}}</label>
          <select :aria-label="tr('批量设置选中功能','Set selected tools')" :disabled="busy||!testPassed||!selectedToolCount" @change="setSelectedRisk">
           <option value="">{{tr('批量设置选中功能…','Set selected tools…')}}</option>
           <option value="read">{{tr('已确认只读','Verified read-only')}}</option>
           <option value="unknown">{{tr('未知：每次确认','Unknown: confirm each call')}}</option>
           <option value="write">{{tr('有副作用：每次确认','Side effects: confirm each call')}}</option>
          </select>
         </div>
         <div v-for="tool in tools" :key="tool.name" class="tool-policy"><div class="tool-head"><label class="check-row"><input v-model="rule(tool).allowed" type="checkbox" :disabled="busy||!testPassed">{{tool.name}}</label><select v-model="rule(tool).risk" :disabled="busy||!testPassed"><option value="unknown">{{tr('未知：每次确认','Unknown: confirm each call')}}</option><option value="read">{{tr('已确认只读','Verified read-only')}}</option><option value="write">{{tr('有副作用：每次确认','Side effects: confirm each call')}}</option></select></div><details><summary>{{tr('说明及参数','Description and schema')}}</summary><p>{{tool.description}}</p><pre>{{JSON.stringify(tool.inputSchema,null,2)}}</pre></details></div>
        </template>
       </section>
      </fieldset>
      </div>
      <div class="mcp-messages"><div v-if="leaveMessage" class="leave-confirm" role="alert"><p>{{leaveMessage}}</p><button type="button" @click="resolveNavigation(false)">{{tr('取消','Cancel')}}</button><button type="button" @click="resolveNavigation(true)">{{tr('继续','Continue')}}</button></div><div v-if="deleteConfirm" role="alert"><p>{{tr('删除此 MCP 服务及所有用户连接？','Delete this MCP service and all user connections?')}}</p><button type="button" :disabled="busy" @click="deleteConfirm=false">{{tr('取消删除','Cancel deletion')}}</button><button type="button" :disabled="busy" @click="remove">{{tr('确认删除','Confirm deletion')}}</button></div><p v-if="notice" role="status">{{notice}}</p><p v-if="problem" class="error" role="alert">{{problem}}</p></div>
      <footer class="mcp-actions"><button v-if="draft.id" class="danger" type="button" :disabled="busy||!!leaveMessage" @click="deleteConfirm=true">{{tr('删除','Delete')}}</button><button v-if="discoveryActive" type="button" :disabled="busy||!!leaveMessage" @click="backToDiscovery">{{tr('返回选择 MCP','Back to MCP choices')}}</button><span class="spacer"/><button type="button" :disabled="busy||!!leaveMessage" @click="closeEditor">{{tr('取消','Cancel')}}</button><button class="primary" :disabled="busy||!!leaveMessage">{{tr('保存','Save')}}</button></footer>
     </form>
    </DialogContent>
   </DialogPortal>
  </DialogRoot>
 </section>
</template>
<style scoped>
.card-head { display: flex; align-items: flex-start; gap: 16px; flex-wrap: wrap; margin-bottom: 8px }
.card-head h2 { margin: 0 }
.card-head p { margin: 4px 0 0 }
.mcp-entry-actions { margin-left: auto; flex: none; display:flex;gap:8px;flex-wrap:wrap }
.pill.failed { background:var(--danger-soft); color:var(--danger) }
.mcp-table { width: 100%; border-collapse: collapse; margin-top: 8px }
.mcp-table th { font-size: 11.5px; font-weight: 600; color: var(--text-muted); text-align: left; padding: 8px 10px; border-bottom: 1px solid var(--border) }
.mcp-table td { padding: 8px 10px; border-bottom: 1px solid var(--border-soft); font-size: 13px; vertical-align: top }
.mcp-table td small { display: block; color: var(--text-faint); font-size: 11px }
.row-link { border: 0; background: transparent; padding: 0; font: inherit; color: var(--link); cursor: pointer; text-align: left }
.row-link:hover { text-decoration: underline }
.pill { display: inline-flex; align-items: center; padding: 1px 8px; border-radius: var(--radius-pill); font-size: 11px; white-space: nowrap }
.pill.on { background: var(--success-soft); color: var(--success) }
.pill.off { background: var(--surface-3); color: var(--text-2) }

/* Configuration dialog: fixed header, scrolling body, pinned actions. */
.mcp-panel { width: min(760px, calc(100vw - 32px)); max-height: 88vh; display: flex; flex-direction: column; padding: 0; overflow: hidden; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-xl); box-shadow: var(--shadow-3) }
.mcp-title { margin: 0; padding: 18px 24px 14px; font-size: 16px; border-bottom: 1px solid var(--border-soft) }
.mcp-form { display: flex; flex-direction: column; flex: 1; min-height: 0 }
.mcp-scroll { flex: 1; min-height: 0; overflow: auto; padding: 4px 24px 12px }
.mcp-fields { margin: 0; padding: 0; border: 0; min-width: 0 }
.mcp-section { padding: 10px 0 2px; border-top: 1px solid var(--border-soft) }
.mcp-section:first-child { border-top: 0 }
.mcp-section h3 { margin: 0 0 4px; font-size: 11px; font-weight: 700; letter-spacing: .07em; text-transform: uppercase; color: var(--text-muted) }
.field-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 0 12px }
.field-grid.three { grid-template-columns: repeat(3, minmax(0, 1fr)) }
.field { display: grid; gap: 5px; margin: 8px 0; font-size: 12.5px; color: var(--text-2); min-width: 0 }
.field input, .field select, .field textarea { width: 100% }
.field textarea { min-height: 62px; resize: vertical }
.field-help { margin: 2px 0 8px; font-size: 11.5px; line-height: 1.5; color: var(--text-muted) }
.check-row { display: flex; align-items: center; gap: 8px; margin: 8px 0; font-size: 13px; color: var(--text-2) }
.check-row input { width: auto; margin: 0 }
.status-row { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin: 4px 0 8px }
.status-row small { color: var(--text-faint); font-size: 11px }
.small-button { font-size: 12px; padding: 5px 9px }
.tool-add { display: flex; gap: 8px; margin: 4px 0 8px }
.tool-add input { flex: 1; min-width: 0; height: 32px; padding: 0 9px; font-size: 13px }
.tool-rules { list-style: none; margin: 0 0 8px; padding: 0 }
.tool-rules li { display: flex; align-items: center; gap: 8px; border-top: 1px solid var(--border-soft) }
.tool-rules li .check-row { flex: 1; min-width: 0; margin: 6px 0 }
.tool-bulk { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; margin:4px 0 8px }
.tool-bulk select { width:auto; margin-left:auto; min-width:180px }
.tool-policy { border-top: 1px solid var(--border-soft); padding: 6px 0 }
.tool-head { display: flex; align-items: center; gap: 10px; flex-wrap: wrap }
.tool-head .check-row { flex: 1; min-width: 0; margin: 4px 0 }
.tool-head select { width: auto; min-width: 180px }
.tool-policy details { margin-top: 4px }
.tool-policy summary { cursor: pointer; font-size: 11.5px; color: var(--text-muted) }
.tool-policy pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: 11.5px; background: var(--surface-sunken); padding: 8px; border-radius: var(--radius-sm) }
.mcp-messages { padding: 6px 24px; background: var(--surface) }
.mcp-messages p { margin: 8px 0 0 }
.mcp-actions { display: flex; align-items: center; gap: 8px; padding: 12px 24px; border-top: 1px solid var(--border); background: var(--surface-2) }
.mcp-actions .spacer { flex: 1 }
.danger { color: var(--danger) }
@media (max-width: 700px) {
  .field-grid, .field-grid.three { grid-template-columns: minmax(0, 1fr) }
  .mcp-panel { width: calc(100vw - 16px); max-height: 92vh }
  .mcp-title, .mcp-scroll, .mcp-actions, .mcp-messages { padding-left: 16px; padding-right: 16px }
}
</style>
