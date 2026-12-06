<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref} from 'vue'
import {captureAIClient} from '../ai'
import {language} from '../i18n'
import {errorMessage} from '../errors'
import {confirmAction} from '../dialogs'
import type {MCPConnection} from '../mcp'
import { DialogContent, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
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
function closeCredential(){if(busy.value)return;selected.value=undefined;credential.value=''}
// The checkbox is the only enable/disable control. Enabling a personal service
// that still needs a credential defers to the credential dialog.
function toggle(row:MCPConnection){
 if(busy.value)return
 // Turning a selection off stays possible even after the administrator
 // disabled the service, so users can always clear it.
 if(row.enabled||row.selected){void connect(row,false);return}
 if(!row.service.enabled)return
 if(row.service.mode==='personal'&&(row.needsCredential||!row.hasCredential)){selected.value=row;credential.value='';return}
 void connect(row,true)
}
function editCredential(row:MCPConnection){selected.value=row;credential.value=''}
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
   <div class="mcp-head">
    <label class="mcp-toggle"><input type="checkbox" :checked="row.enabled||!!row.selected" :disabled="busy||(!row.service.enabled&&!row.enabled&&!row.selected)" :aria-label="`${tr('启用','Enable')} ${row.service.name}`" @click.prevent="toggle(row)"><strong>{{row.service.name}}</strong></label>
    <span class="mcp-kind">{{row.service.mode==='public'?tr('公共服务','Public service'):tr('个人服务','Personal service')}}</span>
   </div>
   <p>{{row.service.description}}</p>
   <small>{{row.enabled?tr('已启用','Enabled'):row.selected?tr('已选择，当前不可用或需要重新启用','Selected; currently unavailable or needs re-enabling'):row.needsCredential?tr('需要配置个人凭据','Personal credential required'):tr('未启用','Not enabled')}}</small>
   <small v-if="row.service.mode==='public'&&row.service.lastCheckStatus==='unavailable'">{{tr('公共服务暂不可用，请联系管理员。','This public service is unavailable. Contact the administrator.')}}</small>
   <small v-if="row.service.mode==='public'">{{tr('使用管理员配置的共享第三方账户。','Uses the shared third-party account configured by the administrator.')}}</small>
   <small v-else>{{row.service.credentialHelp}}</small>
   <div class="actions">
    <template v-if="row.service.mode==='personal'&&(row.enabled||row.hasCredential)"><button type="button" class="link-button" :disabled="busy" @click="editCredential(row)">{{row.hasCredential?tr('更新个人凭据','Update my credential'):tr('配置个人凭据','Configure my credential')}}</button><button v-if="row.hasCredential" type="button" class="link-button danger" :disabled="busy" @click="clear(row)">{{tr('清除凭据','Clear credential')}}</button></template>
    <small v-if="!row.service.enabled">{{tr('管理员已停用','Disabled by administrator')}}</small>
   </div>
  </div>
  <p v-if="problem&&!selected" class="error" role="alert">{{problem}}</p>

  <DialogRoot :open="!!selected" @update:open="value=>{if(!value)closeCredential()}">
   <DialogPortal>
    <DialogOverlay class="dialog-overlay"/>
    <DialogContent class="choice-dialog dialog-surface" :aria-label="selected?selected.service.name:tr('个人凭据','Personal credential')">
     <DialogTitle as-child><h2>{{selected?.service.name}}</h2></DialogTitle>
     <form v-if="selected" @submit.prevent="connect(selected,true,credential)">
      <p>{{selected.service.description}}</p>
      <label>{{selected.service.credentialLabel||tr('个人凭据','Personal credential')}}<input v-model="credential" type="password" autocomplete="new-password" maxlength="16384" required :disabled="busy"></label>
      <p class="muted">{{selected.service.credentialHelp}}</p>
      <small class="muted">{{tr('凭据仅加密保存在当前服务端，不会发送给 AI 模型。','Stored encrypted on this server and never sent to the AI model.')}}</small>
      <p v-if="problem" class="error" role="alert">{{problem}}</p>
      <div class="choice-dialog-actions"><button type="button" :disabled="busy" @click="closeCredential">{{tr('取消','Cancel')}}</button><button class="primary" :disabled="busy">{{tr('验证并启用','Verify and enable')}}</button></div>
     </form>
    </DialogContent>
   </DialogPortal>
  </DialogRoot>
 </section>
</template>
<style scoped>
.mcp-row{padding:12px 0;border-top:1px solid var(--border)}
.mcp-row p{margin:6px 0}
.mcp-head{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.mcp-toggle{display:inline-flex;align-items:center;gap:9px;margin:0;cursor:pointer;min-width:0}
.mcp-toggle input{width:auto;margin:0;flex:none}
.mcp-toggle strong{font-size:14px;font-weight:600;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.mcp-kind{font-size:11.5px;color:var(--text-muted)}
.actions{display:flex;align-items:center;gap:14px;margin-top:8px;flex-wrap:wrap}
.link-button{border:0;background:transparent;padding:0;font-size:12px;color:var(--link);cursor:pointer}
.link-button:hover{text-decoration:underline}
.link-button:disabled{opacity:.45;cursor:default;text-decoration:none}
.link-button.danger{color:var(--danger)}
.mcp-services small{display:block}
.error{white-space:pre-wrap}
</style>
