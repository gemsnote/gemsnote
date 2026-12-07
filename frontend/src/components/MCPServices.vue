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
  <div v-if="rows.length" class="mcp-table-wrap">
   <table class="mcp-table" :aria-label="tr('MCP 服务','MCP services')">
    <colgroup><col class="mcp-select-col"><col class="mcp-name-col"><col class="mcp-kind-col"><col><col class="mcp-actions-col"></colgroup>
    <thead><tr><th><span class="selection-label">{{tr('选择','Select')}}</span></th><th>{{tr('名称','Name')}}</th><th>{{tr('类型','Type')}}</th><th>{{tr('说明','Description')}}</th><th>{{tr('操作','Actions')}}</th></tr></thead>
    <tbody><tr v-for="row in rows" :key="row.service.id" class="mcp-row">
     <td class="mcp-select"><input :id="`mcp-enable-${row.service.id}`" type="checkbox" :checked="row.enabled||!!row.selected" :disabled="busy||(!row.service.enabled&&!row.enabled&&!row.selected)" :aria-label="`${tr('启用','Enable')} ${row.service.name}`" @click.prevent="toggle(row)"></td>
     <td><label class="mcp-toggle" :for="`mcp-enable-${row.service.id}`" :title="row.service.name"><strong>{{row.service.name}}</strong></label></td>
     <td class="mcp-kind">{{row.service.mode==='public'?tr('公共服务','Public service'):tr('个人服务','Personal service')}}</td>
     <td>
      <span class="mcp-description" :title="[row.service.description,row.service.mode==='public'?tr('使用管理员配置的共享第三方账户。','Uses the shared third-party account configured by the administrator.'):row.service.credentialHelp].filter(Boolean).join('\n')">{{row.service.description||(row.service.mode==='public'?tr('使用管理员配置的共享第三方账户。','Uses the shared third-party account configured by the administrator.'):row.service.credentialHelp)}}</span>
      <small v-if="!row.service.enabled">{{tr('管理员已停用','Disabled by administrator')}}</small>
      <small v-if="!row.enabled&&row.selected">{{tr('已选择，当前不可用或需要重新启用','Selected; currently unavailable or needs re-enabling')}}</small>
      <small v-else-if="!row.enabled&&row.needsCredential">{{tr('需要配置个人凭据','Personal credential required')}}</small>
      <small v-if="row.service.mode==='public'&&row.service.lastCheckStatus==='unavailable'">{{tr('公共服务暂不可用，请联系管理员。','This public service is unavailable. Contact the administrator.')}}</small>
     </td>
     <td><div class="actions">
      <template v-if="row.service.mode==='personal'&&(row.enabled||row.hasCredential)"><button type="button" class="link-button" :disabled="busy" @click="editCredential(row)">{{row.hasCredential?tr('更新个人凭据','Update my credential'):tr('配置个人凭据','Configure my credential')}}</button><button v-if="row.hasCredential" type="button" class="link-button danger" :disabled="busy" @click="clear(row)">{{tr('清除凭据','Clear credential')}}</button></template>
     </div></td>
    </tr></tbody>
   </table>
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
.mcp-table-wrap{max-width:100%;overflow-x:auto}
.mcp-table{width:100%;min-width:600px;table-layout:fixed;border-collapse:collapse}
.mcp-table th,.mcp-table td{padding:10px 8px;text-align:left;vertical-align:middle;border-bottom:1px solid var(--border-soft)}
.mcp-table th{font-size:11.5px;font-weight:600;color:var(--text-muted)}
.mcp-table td{font-size:13px}
.mcp-select-col{width:32px}.mcp-name-col{width:23%}.mcp-kind-col{width:112px}.mcp-actions-col{width:240px}
.mcp-select input{display:block;width:auto;margin:0;cursor:pointer}
.mcp-select input:disabled{cursor:default}
.selection-label{position:absolute;width:1px;height:1px;padding:0;overflow:hidden;clip-path:inset(50%);white-space:nowrap}
.mcp-toggle{display:block;margin:0;cursor:pointer;min-width:0}
.mcp-toggle strong{display:block;font-size:13px;font-weight:600;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.mcp-description{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.mcp-table .mcp-kind{font-size:11.5px;color:var(--text-muted);white-space:nowrap}
.actions{display:flex;align-items:center;gap:12px;white-space:nowrap}
.link-button{border:0;background:transparent;padding:0;font-size:12px;color:var(--link);cursor:pointer}
.link-button:hover{text-decoration:underline}
.link-button:disabled{opacity:.45;cursor:default;text-decoration:none}
.link-button.danger{color:var(--danger)}
.mcp-services small{display:block}
.error{white-space:pre-wrap}
</style>
