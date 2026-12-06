<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref} from 'vue'
import {captureAIClient} from '../ai'
import {language} from '../i18n'
import {errorMessage} from '../errors'
import {confirmAction} from '../dialogs'
import type {MCPConnection} from '../mcp'
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const client=captureAIClient(),rows=ref<MCPConnection[]>([]),busy=ref(false),problem=ref(''),selected=ref<MCPConnection>(),credential=ref('')
async function load(){const result=await client.request('/mcp/services');rows.value=result.Services}
onMounted(()=>load().catch(e=>problem.value=errorMessage(e)))
onBeforeUnmount(()=>{credential.value='';client.close()})
async function connect(row:MCPConnection,enabled:boolean,secret?:string){
 if(busy.value)return
 busy.value=true;problem.value=''
 try{await client.request(`/mcp/services/${row.service.id}/connection`,{version:row.service.version,enabled,...(secret!==undefined?{credential:secret}:{})},{method:'PUT'});credential.value='';selected.value=undefined;await load()}
 catch(e){problem.value=errorMessage(e)}finally{busy.value=false}
}
function enable(row:MCPConnection){if(row.service.mode==='personal'&&row.needsCredential){selected.value=row;credential.value=''}else void connect(row,true)}
async function clear(row:MCPConnection){
 if(busy.value||!await confirmAction(tr('清除个人凭据并停用此 MCP 服务？','Clear your credential and disable this MCP service?')))return
 busy.value=true;problem.value=''
 try{await client.request(`/mcp/services/${row.service.id}/credential`,{},{method:'DELETE'});await load()}catch(e){problem.value=errorMessage(e)}finally{busy.value=false}
}
</script>
<template>
 <section class="card mcp-services"><h2>{{tr('MCP 服务','MCP services')}}</h2>
  <p v-if="!rows.length">{{tr('管理员尚未配置 MCP 服务。','No MCP services have been configured by an administrator.')}}</p>
  <div v-for="row in rows" :key="row.service.id" class="mcp-row">
   <strong>{{row.service.name}}</strong> · {{row.service.mode==='public'?tr('公共服务','Public service'):tr('个人服务','Personal service')}}
   <p>{{row.service.description}}</p>
   <small>{{row.enabled?tr('已启用','Enabled'):row.selected?tr('已选择，当前不可用或需要重新启用','Selected; currently unavailable or needs re-enabling'):row.needsCredential?tr('需要配置个人凭据','Personal credential required'):tr('未启用','Not enabled')}}</small>
   <small v-if="row.service.mode==='public'&&row.service.lastCheckStatus==='unavailable'">{{tr('公共服务暂不可用，请联系管理员。','This public service is unavailable. Contact the administrator.')}}</small>
   <small v-if="row.service.mode==='public'">{{tr('使用管理员配置的共享第三方账户。','Uses the shared third-party account configured by the administrator.')}}</small>
   <small v-else>{{row.service.credentialHelp}}</small>
   <div class="actions"><button v-if="row.enabled" :disabled="busy" @click="connect(row,false)">{{tr('停用','Disable')}}</button><button v-else :disabled="busy||!row.service.enabled" @click="enable(row)">{{tr('启用','Enable')}}</button>
    <button v-if="row.selected&&!row.enabled" :disabled="busy" @click="connect(row,false)">{{tr('停用','Disable')}}</button>
    <template v-if="row.service.mode==='personal'"><button :disabled="busy||!row.service.enabled" @click="selected=row;credential=''">{{tr('配置个人凭据','Configure my credential')}}</button><button v-if="row.hasCredential" :disabled="busy" @click="clear(row)">{{tr('清除凭据','Clear credential')}}</button></template>
    <small v-if="!row.service.enabled">{{tr('管理员已停用','Disabled by administrator')}}</small>
   </div>
  </div>
  <div v-if="selected" class="credential-form"><form @submit.prevent="connect(selected!,true,credential)">
   <h3>{{selected.service.name}}</h3><label>{{selected.service.credentialLabel||tr('个人凭据','Personal credential')}}<input v-model="credential" type="password" autocomplete="new-password" maxlength="16384" required :disabled="busy"></label>
   <p>{{selected.service.credentialHelp}}</p><small>{{tr('凭据仅加密保存在当前服务端，不会发送给 AI 模型。','Stored encrypted on this server and never sent to the AI model.')}}</small>
   <div class="actions"><button :disabled="busy">{{tr('验证并启用','Verify and enable')}}</button><button type="button" :disabled="busy" @click="selected=undefined;credential=''">{{tr('取消','Cancel')}}</button></div>
  </form></div>
  <p v-if="problem" class="error" role="alert">{{problem}}</p>
 </section>
</template>
<style scoped>
.mcp-row{padding:12px 0;border-top:1px solid var(--border)}.mcp-row p{margin:6px 0}.actions{display:flex;align-items:center;gap:8px;margin-top:10px;flex-wrap:wrap}.credential-form{padding:14px;background:var(--surface-3);border-radius:var(--radius-sm)}.mcp-services small{display:block}.error{white-space:pre-wrap}
</style>
