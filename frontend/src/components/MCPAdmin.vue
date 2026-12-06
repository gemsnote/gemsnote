<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref,computed} from 'vue'
import {captureAIClient} from '../ai'
import {language,formatDate} from '../i18n'
import {errorMessage} from '../errors'
import {confirmAction} from '../dialogs'
import type {MCPService,MCPTool,MCPPolicy} from '../mcp'
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const client=captureAIClient(),rows=ref<MCPService[]>([]),draft=ref<MCPService>(),credential=ref(''),clearCredential=ref(false),busy=ref(false),problem=ref(''),notice=ref(''),tools=ref<MCPTool[]>([]),policies=ref<MCPPolicy[]>([])
const savedConfig=ref(''),restrictTools=ref(false),newToolName=ref('')
function signature(s:MCPService){return JSON.stringify([s.name,s.description,s.mode,s.endpoint,s.auth,s.auth==='header'?s.header:'',s.credentialLabel,s.credentialHelp,s.enabled,s.timeoutSeconds||0,s.concurrency||0,s.dailyCalls||0])}
const dirty=computed(()=>!!draft.value&&(signature(draft.value)!==savedConfig.value||!!credential.value||clearCredential.value))
function checkLabel(status?:string){return ({unchecked:tr('尚未检查','Not checked'),connected:tr('连接成功','Connected'),unavailable:tr('连接失败','Connection failed'),'configuration-valid':tr('配置有效，待用户认证','Configuration valid; awaiting user authentication')} as Record<string,string>)[status||'unchecked']||tr('尚未检查','Not checked')}
function acceptService(s:MCPService){draft.value={...s,timeoutSeconds:s.timeoutSeconds??0,concurrency:s.concurrency??0,dailyCalls:s.dailyCalls??0,lastCheckStatus:s.lastCheckStatus||'unchecked'};savedConfig.value=signature(draft.value)}
async function details(){if(!draft.value?.id)return;const result=await client.request(`/admin/mcp/services/${draft.value.id}/tools`);acceptService(result.Service);tools.value=result.Tools||[];policies.value=(result.Policies||[]).filter((p:MCPPolicy)=>p.name!=='*');restrictTools.value=(result.Policies||[]).some((p:MCPPolicy)=>p.name==='*'&&!p.allowed)}
function addPersonalRule(){const name=newToolName.value.trim();if(!name||name==='*'||policies.value.some(p=>p.name===name)){problem.value=tr('请输入不同的完整工具名。','Enter a unique, exact tool name.');return}if(policies.value.length>=255){problem.value=tr('最多配置 255 个工具名。','At most 255 tool names can be configured.');return}policies.value.push({name,allowed:true,risk:'unknown',schemaDigest:''});newToolName.value='';problem.value=''}
async function load(){rows.value=(await client.request('/admin/mcp/services')).Services}
onMounted(()=>load().catch(e=>problem.value=errorMessage(e)));onBeforeUnmount(()=>{credential.value='';client.close()})
async function edit(s?:MCPService){
 if(busy.value)return
 problem.value='';notice.value='';credential.value='';clearCredential.value=false;tools.value=[];policies.value=[]
 restrictTools.value=false;newToolName.value=''
 acceptService(s||{id:'',name:'',description:'',mode:'public',endpoint:'',auth:'none',header:'',credentialLabel:'',credentialHelp:'',enabled:false,configured:false,version:0,authVersion:0,credentialVersion:0,policyVersion:0,timeoutSeconds:0,concurrency:0,dailyCalls:0,lastCheckStatus:'unchecked'})
 if(s){busy.value=true;try{await details()}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}}
}
async function save(){
 if(!draft.value||busy.value)return
 busy.value=true;problem.value='';notice.value=''
 try{
  const d=draft.value
  const result=await client.request(d.id?`/admin/mcp/services/${d.id}`:'/admin/mcp/services',{...d,header:d.auth==='header'?d.header:'',...(credential.value?{credential:credential.value}:{}),clearCredential:clearCredential.value},{method:d.id?'PATCH':'POST'})
  credential.value='';clearCredential.value=false;acceptService(result.Service);await details();await load();notice.value=draft.value?.mode==='public'?tr('已保存。公共服务请测试连接并批准工具。','Saved. Test public services and approve their tools.'):tr('已保存。用户可以配置自己的凭据。','Saved. Users can configure their own credentials.')
 }catch(e){problem.value=errorMessage(e)}finally{busy.value=false}
}
async function remove(){
 if(!draft.value?.id||busy.value||!await confirmAction(tr('删除此 MCP 服务及所有用户连接？','Delete this MCP service and all user connections?')))return
 busy.value=true;problem.value=''
 try{await client.request(`/admin/mcp/services/${draft.value.id}`,{version:draft.value.version},{method:'DELETE'});draft.value=undefined;await load()}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}
}
async function test(){
 if(!draft.value?.id||busy.value||dirty.value)return
 busy.value=true;problem.value='';notice.value=''
 try{const result=await client.request(`/admin/mcp/services/${draft.value.id}/test`,{version:draft.value.version});tools.value=result.Tools||[];notice.value=result.Authenticated?tr('连接成功，请确认允许使用的工具及风险。','Connected. Review permitted tools and their risks.'):tr('配置有效。个人服务需要用户提供凭据后才能验证连接。','Configuration valid. Users must supply their credentials to verify this personal service.')}
 catch(e){problem.value=errorMessage(e)}finally{try{await details();await load()}catch(e){if(!problem.value)problem.value=errorMessage(e)}busy.value=false}
}
function rule(t:MCPTool){let p=policies.value.find(p=>p.name===t.name);if(!p){p={name:t.name,allowed:false,risk:'unknown',schemaDigest:t.schemaDigest};policies.value.push(p)}return p}
async function savePolicies(){
 if(!draft.value||busy.value||dirty.value)return
 busy.value=true;problem.value=''
 try{const personal=draft.value.mode==='personal';const rules=personal?policies.value.map(p=>({name:p.name,allowed:p.allowed,risk:'unknown',schemaDigest:''})):policies.value.map(p=>({...p,schemaDigest:tools.value.find(t=>t.name===p.name)?.schemaDigest||p.schemaDigest}));if(personal&&restrictTools.value)rules.push({name:'*',allowed:false,risk:'unknown',schemaDigest:''});const result=await client.request(`/admin/mcp/services/${draft.value.id}/tools`,{version:draft.value.version,policies:rules},{method:'PUT'});acceptService(result.Service);await load();notice.value=tr('工具策略已保存','Tool policies saved')}
 catch(e){problem.value=errorMessage(e)}finally{busy.value=false}
}
</script>
<template>
 <section class="card"><h2>{{tr('MCP 服务','MCP services')}}</h2><button @click="edit()">{{tr('添加服务','Add service')}}</button>
  <table><thead><tr><th>{{tr('名称','Name')}}</th><th>{{tr('类型','Type')}}</th><th>{{tr('认证','Authentication')}}</th><th>{{tr('状态','Status')}}</th><th>{{tr('最近检查','Last check')}}</th></tr></thead><tbody><tr v-for="s in rows" :key="s.id"><td><button :disabled="busy" @click="edit(s)">{{s.name}}</button></td><td>{{s.mode==='public'?tr('公共','Public'):tr('个人','Personal')}}</td><td>{{s.auth}}</td><td>{{s.enabled?tr('启用','Enabled'):tr('停用','Disabled')}}</td><td>{{checkLabel(s.lastCheckStatus)}}<small v-if="s.lastCheckedAt">{{formatDate(s.lastCheckedAt)}}</small></td></tr></tbody></table>
  <div v-if="draft" class="mcp-editor" role="dialog" aria-modal="true" :aria-label="tr('MCP 服务配置','MCP service configuration')"><div class="mcp-panel"><form @submit.prevent="save">
   <h3>{{tr('MCP 服务配置','MCP service configuration')}}</h3>
   <fieldset :disabled="busy"><label>{{tr('名称','Name')}}<input v-model="draft.name" required maxlength="120"></label><label>{{tr('说明','Description')}}<textarea v-model="draft.description" maxlength="2000"/></label>
    <label>{{tr('类型','Type')}}<select v-model="draft.mode" @change="credential='';clearCredential=false;if(draft.mode==='personal'&&draft.auth==='none')draft.auth='bearer'"><option value="public">{{tr('公共服务：管理员凭据','Public: administrator credential')}}</option><option value="personal">{{tr('个人服务：用户凭据','Personal: user credential')}}</option></select></label>
    <label>{{tr('固定 MCP 地址','Fixed MCP endpoint')}}<input v-model="draft.endpoint" type="url" required maxlength="2048"></label>
    <small>{{tr('支持公共 HTTPS 地址；内网服务须由部署配置 mcp.private_origins 允许。仅支持 Streamable HTTP。','Public HTTPS addresses are supported; private services must be permitted by mcp.private_origins. Streamable HTTP only.')}}</small>
    <label>{{tr('认证方式','Authentication')}}<select v-model="draft.auth" @change="credential='';clearCredential=false"><option v-if="draft.mode==='public'" value="none">{{tr('无认证','None')}}</option><option value="bearer">Bearer Token</option><option value="header">API Key Header</option></select></label>
    <label v-if="draft.auth==='header'">{{tr('请求头名称','Header name')}}<input v-model="draft.header" required placeholder="X-API-Key" maxlength="80"></label>
    <template v-if="draft.mode==='public'&&draft.auth!=='none'"><label>{{tr('公共凭据（不回显，留空保留）','Public credential (never displayed; leave empty to retain)')}}<input v-model="credential" type="password" autocomplete="new-password" maxlength="16384"></label><label><input v-model="clearCredential" type="checkbox">{{tr('清除公共凭据（需同时停用）','Clear public credential (also disable service)')}}</label></template>
    <template v-if="draft.mode==='personal'"><label>{{tr('凭据字段名称','Credential field label')}}<input v-model="draft.credentialLabel" maxlength="120"></label><label>{{tr('凭据获取说明','Credential instructions')}}<textarea v-model="draft.credentialHelp" maxlength="2000"/></label></template>
    <label><input v-model="draft.enabled" type="checkbox">{{tr('全局启用','Globally enabled')}}</label>
    <h4>{{tr('服务限额','Service limits')}}</h4><div class="service-controls"><label>{{tr('调用超时（秒）','Call timeout (seconds)')}}<input v-model.number="draft.timeoutSeconds" type="number" min="0" max="30" step="1" required></label><label>{{tr('服务并发上限','Service concurrency limit')}}<input v-model.number="draft.concurrency" type="number" min="0" max="128" step="1" required></label><label>{{tr('每日调用上限','Daily call limit')}}<input v-model.number="draft.dailyCalls" type="number" min="0" max="1000000" step="1" required></label></div><small>{{tr('0 表示继承部署默认值。超时可设为 5–30 秒；实际额度不会超过部署者设置的上限。','0 inherits deployment defaults. Timeout accepts 5–30 seconds. Effective quotas cannot exceed operator limits.')}}</small>
   </fieldset>
  <div v-if="draft.id"><p>{{checkLabel(draft.lastCheckStatus)}} <small v-if="draft.lastCheckedAt">{{formatDate(draft.lastCheckedAt)}}</small></p><p v-if="dirty">{{tr('请先保存配置，再测试连接或保存工具策略。','Save configuration changes before testing or saving tool policies.')}}</p><button type="button" :disabled="busy||dirty" @click="test">{{tr('测试连接／刷新工具','Test connection / refresh tools')}}</button>
   <p v-if="draft.mode==='personal'">{{tr('每个用户以自己的凭据发现工具。未分类工具始终逐次确认。','Each user discovers tools using their own credential. Unclassified tools always require confirmation.')}}</p>
   <template v-if="draft.mode==='personal'"><label><input v-model="restrictTools" type="checkbox" :disabled="busy||dirty">{{tr('仅允许下列勾选的工具','Allow only the checked tools below')}}</label><small>{{tr('未开启时允许用户发现的所有工具，明确禁用的名称除外。工具名必须完整匹配，不支持通配符。','Otherwise allow discovered tools except explicitly denied names. Names must match exactly; no wildcards.')}}</small><div class="personal-tool-add"><input v-model="newToolName" :disabled="busy||dirty" maxlength="128" :aria-label="tr('完整工具名','Exact tool name')" @keydown.enter.prevent="addPersonalRule"><button type="button" :disabled="busy||dirty" @click="addPersonalRule">{{tr('添加工具规则','Add tool rule')}}</button></div><div v-for="p in policies" :key="p.name" class="tool-policy"><label><input v-model="p.allowed" type="checkbox" :disabled="busy||dirty">{{p.name}}</label><button type="button" :disabled="busy||dirty" @click="policies=policies.filter(item=>item.name!==p.name)">{{tr('移除规则','Remove rule')}}</button></div></template>
   <template v-else><div v-for="tool in tools" :key="tool.name" class="tool-policy"><label><input v-model="rule(tool).allowed" type="checkbox" :disabled="busy||dirty">{{tool.name}}</label><select v-model="rule(tool).risk" :disabled="busy||dirty"><option value="unknown">{{tr('未知：每次确认','Unknown: confirm each call')}}</option><option value="read">{{tr('已确认只读','Verified read-only')}}</option><option value="write">{{tr('有副作用：每次确认','Side effects: confirm each call')}}</option></select><details><summary>{{tr('说明及参数','Description and schema')}}</summary><p>{{tool.description}}</p><pre>{{JSON.stringify(tool.inputSchema,null,2)}}</pre></details></div></template>
   <button v-if="tools.length||draft.mode==='personal'" type="button" :disabled="busy||dirty" @click="savePolicies">{{tr('保存工具策略','Save tool policies')}}</button>
  </div><p v-if="notice" role="status">{{notice}}</p><p v-if="problem" class="error" role="alert">{{problem}}</p>
   <div class="mcp-actions"><button v-if="draft.id" class="danger" type="button" :disabled="busy" @click="remove">{{tr('删除','Delete')}}</button><span/><button :disabled="busy">{{tr('保存','Save')}}</button><button type="button" :disabled="busy" @click="draft=undefined;credential=''">{{tr('取消','Cancel')}}</button></div>
  </form>
  </div></div><p v-if="problem&&!draft" class="error" role="alert">{{problem}}</p>
 </section>
</template>
<style scoped>
.mcp-editor{position:fixed;inset:0;background:var(--backdrop);z-index:100;display:grid;place-items:center;padding:24px}.mcp-panel{background:var(--surface);border-radius:var(--radius-lg);padding:24px;width:min(720px,100%);max-height:90vh;overflow:auto}.mcp-panel fieldset{padding:0;border:0}.mcp-actions{display:flex;gap:8px;margin:16px 0}.mcp-actions span{flex:1}.danger{color:var(--danger)}.tool-policy{padding:10px 0;border-top:1px solid var(--border)}.mcp-panel pre{white-space:pre-wrap;overflow-wrap:anywhere;font-size:12px}.mcp-panel small{display:block}.mcp-panel label{display:block;margin:8px 0}
.service-controls{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px}.service-controls input{width:100%}.personal-tool-add{display:flex;gap:8px;margin-top:12px}.personal-tool-add input{flex:1;min-width:0}
</style>
