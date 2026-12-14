<script setup lang="ts">
import {errorMessage} from '../errors'
import { ref, computed, nextTick, onMounted, onUnmounted } from 'vue'
import { useRouter, useRoute, onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import { request } from '../api'
import Navigation from '../components/Navigation.vue'
import MCPAdmin from '../components/MCPAdmin.vue'
import UiIcon from '../components/UiIcon.vue'
import PaginationBar from '../components/PaginationBar.vue'
import {t} from '../i18n'
import {confirmAction} from '../dialogs'
import {setAssistantAccount} from '../globalAssistant'
import {DialogRoot,DialogPortal,DialogOverlay,DialogContent,DialogTitle} from 'reka-ui'

const mcpAdmin=ref<InstanceType<typeof MCPAdmin>>()
function settingsSignature(settings:any){return JSON.stringify(Object.entries(settings||{}).filter(([,value])=>value!==''&&value!==undefined&&value!==null).sort(([a],[b])=>a.localeCompare(b)).map(([key,value])=>[key,String(value)]))}
const settingsSnapshot=ref('')
const settingsDirty=computed(()=>settingsSnapshot.value!==''&&settingsSignature(data.value.Settings)!==settingsSnapshot.value)
const hasUnsavedChanges=computed(()=>settingsDirty.value||!!mcpAdmin.value?.hasUnsavedChanges||!!(newUserOpen.value&&(username.value||email.value))||!!(resetId.value&&(resetPwd.value||resetConfirm.value)))
let navigationPrompt:Promise<boolean>|undefined
function confirmNavigation(switching:boolean):Promise<boolean>{
 if(!hasUnsavedChanges.value)return Promise.resolve(true)
 if(navigationPrompt)return navigationPrompt
 const text=t(switching?'有未保存的更改，仍要切换标签吗？更改会暂时保留。':'有未保存的更改，离开后将丢失。确定离开吗？')
 const inline=mcpAdmin.value?.confirmNavigation(text)
 navigationPrompt=(inline||confirmAction(text)).finally(()=>{navigationPrompt=undefined})
 return navigationPrompt
}
onBeforeRouteLeave(()=>confirmNavigation(false))
onBeforeRouteUpdate((to,from)=>{
 const tab=(hash:string)=>adminTabs.find(item=>`#${item.id}`===hash)?.id||'user-management'
 return tab(to.hash)!==tab(from.hash)?confirmNavigation(true):true
})
function beforeUnload(event:BeforeUnloadEvent){if(hasUnsavedChanges.value){event.preventDefault();event.returnValue=''}}
onMounted(()=>window.addEventListener('beforeunload',beforeUnload))
onUnmounted(()=>window.removeEventListener('beforeunload',beforeUnload))
const roleBusy=ref(false)
const mcpDiscoveryEnabled=ref(true),mcpConfigured=ref(false),mcpChecking=ref(false),mcpError=ref('')
async function checkMCP(){
 if(mcpChecking.value)return
 mcpChecking.value=true;mcpError.value=''
 try{const bootstrap=await request('/web/bootstrap');mcpConfigured.value=bootstrap.MCP?.Configured===true;mcpDiscoveryEnabled.value=bootstrap.MCP?.DiscoveryEnabled!==false}catch(error){mcpError.value=errorMessage(error)}finally{mcpChecking.value=false}
}
const data = ref<any>({ Users: [], Settings: {} })
const router = useRouter()
const route = useRoute()
const adminTabs=[{id:'user-management',label:'用户管理'},{id:'site-settings',label:'站点与邮件'},{id:'mcp-settings',label:'MCP 服务'}] as const
const activeTab=computed(()=>adminTabs.find(tab=>`#${tab.id}`===route.hash)?.id||'user-management')
function selectTab(id:string){return router.replace({hash:`#${id}`})}
async function tabKeydown(event:KeyboardEvent,index:number){
 let target=index
 if(event.key==='ArrowRight')target=(index+1)%adminTabs.length
 else if(event.key==='ArrowLeft')target=(index+adminTabs.length-1)%adminTabs.length
 else if(event.key==='Home')target=0
 else if(event.key==='End')target=adminTabs.length-1
 else return
 event.preventDefault()
 await selectTab(adminTabs[target].id)
 await nextTick()
 document.getElementById(`admin-tab-${activeTab.value}`)?.focus()
}
const user = ref<any>({})
const message = ref(''), keywords = ref(''), page = ref(1)
const username = ref(''), email = ref(''), resetId = ref(''), resetPwd = ref('')
const resetName=ref(''),resetConfirm=ref(''),resetError=ref(''),resetResult=ref(''),resetBusy=ref(false),resetDisabled=ref(false)
function openPasswordReset(target:any){resetId.value=target.UserId;resetName.value=target.Username;resetDisabled.value=target.Flag==='D';resetPwd.value='';resetConfirm.value='';resetError.value='';resetResult.value=''}
function closePasswordReset(){if(resetBusy.value)return;resetId.value='';resetPwd.value='';resetConfirm.value='';resetError.value='';resetResult.value=''}
async function resetPassword(){
 if(resetBusy.value)return
 resetError.value='';resetResult.value=''
 if(resetPwd.value.length<8){resetError.value=t('密码至少需要8个字符');return}
 if(resetPwd.value!==resetConfirm.value){resetError.value=t('两次输入的密码不一致');return}
 resetBusy.value=true
 try{await request('/web/adminResetPwd',{userId:resetId.value,pwd:resetPwd.value});resetPwd.value='';resetConfirm.value='';resetResult.value=t(resetDisabled.value?'密码已重置，账号仍为禁用状态。':'密码已重置，用户现在可以使用新密码登录。')}
 catch(error){resetError.value=errorMessage(error)}
 finally{resetBusy.value=false}
}

const resendBusy=ref(false)
const verification=ref<Record<string,{state:string;error:string;taskId:string}>>({})
const verificationTimers=new Map<string,ReturnType<typeof setTimeout>>()
async function checkVerification(userId:string){
 const task=verification.value[userId]
 if(!task?.taskId)return
 try{
  const status=await request('/user/emailStatus',{userId,taskId:task.taskId},{signal:mailAbort.signal})
  if(verification.value[userId]!==task)return
  task.state=status.State;task.error=status.Error?errorMessage(status.Error):''
  if(status.State==='queued'||status.State==='sending')verificationTimers.set(userId,setTimeout(()=>checkVerification(userId),2000))
  else verificationTimers.delete(userId)
 }catch(error){if(!mailAbort.signal.aborted){task.state='failed';task.error=errorMessage(error)}}
}
async function resendVerification(target:any){
 if(resendBusy.value||target.Verified||target.Flag==='D'||['queued','sending'].includes(verification.value[target.UserId]?.state))return
 resendBusy.value=true
 try{
  if(!await confirmAction(t('是否向 {email} 重发验证邮件？',{email:target.Email})))return
  if(mailAbort.signal.aborted)return
  const result=await request('/api2/admin/resendVerification',{userId:target.UserId},{signal:mailAbort.signal})
  verification.value[target.UserId]={state:'queued',error:'',taskId:result.TaskId}
  verificationTimers.set(target.UserId,setTimeout(()=>checkVerification(target.UserId),1000))
 }catch(error){if(!mailAbort.signal.aborted)verification.value[target.UserId]={state:'failed',error:errorMessage(error),taskId:''}}
 finally{resendBusy.value=false}
}

const settingsSaving=ref(false),settingsResult=ref(''),settingsError=ref('')
async function saveSettings(){
 if(settingsSaving.value)return
 settingsSaving.value=true;settingsResult.value='';settingsError.value=''
 try{
  await request('/web/adminSettings',{...data.value.Settings})
  data.value.Settings.emailPassword=''
  settingsSnapshot.value=settingsSignature(data.value.Settings)
  settingsResult.value='设置已保存'
 }catch(error){settingsError.value=errorMessage(error)}
 finally{settingsSaving.value=false}
}

const creating = ref(false), createError=ref('')
const newUserDialog=ref<HTMLDialogElement>(),newUserOpen=ref(false)
function openUserDialog(){username.value='';email.value='';createError.value='';newUserOpen.value=true;newUserDialog.value?.showModal()}
function closeUserDialog(){if(creating.value)return;newUserDialog.value?.close();newUserOpen.value=false;username.value='';email.value='';createError.value=''}
const created = ref<{username:string;email:string;userId:string;taskId:string;state:string;error:string}|null>(null)
let mailTimer:ReturnType<typeof setTimeout>|undefined
const mailAbort=new AbortController()
onUnmounted(()=>{clearTimeout(mailTimer);verificationTimers.forEach(clearTimeout);mailAbort.abort()})
function dismissInvitation(){created.value=null;clearTimeout(mailTimer)}
async function checkInvitation() {
 const item=created.value
 if(!item?.taskId)return
 try {
  const status=await request('/user/emailStatus',{taskId:item.taskId,userId:item.userId},{signal:mailAbort.signal})
  if(created.value!==item)return
  item.state=status.State;item.error=status.Error?errorMessage(status.Error):''
  if(status.State==='queued'||status.State==='sending')mailTimer=setTimeout(checkInvitation,2000)
 }catch(error){if(!mailAbort.signal.aborted&&created.value===item){item.state='failed';item.error=errorMessage(error)}}
}
async function createUser() {
 if(creating.value)return
 creating.value=true;createError.value=''
 try {
  const name=username.value.trim(),address=email.value.trim()
  const result=await request('/web/adminRegister',{username:name,email:address})
  clearTimeout(mailTimer)
  created.value={username:name,email:address,userId:result.UserId,taskId:result.TaskId,state:result.MailError?'failed':'queued',error:result.MailError?errorMessage(result.MailError):''}
  username.value='';email.value='';newUserDialog.value?.close();newUserOpen.value=false
  message.value=t('用户已创建，请用户通过验证邮件设置密码。')
  if(result.TaskId)mailTimer=setTimeout(checkInvitation,1000)
  await load()
 }catch(error){createError.value=errorMessage(error)}
 finally{creating.value=false}
}

async function load() {
  try {const result=await request('/web/adminData', { keywords: keywords.value, page: page.value });if(settingsDirty.value)result.Settings=data.value.Settings;else settingsSnapshot.value=settingsSignature(result.Settings);data.value=result}
  catch (error) { message.value = errorMessage(error) }
}
async function action(path: string, params: any) {
  try { await request(path, params); message.value = t('操作成功'); await load() }
  catch (error) { message.value = errorMessage(error) }
}
async function setRole(target:any,event:Event){
 const select=event.target as HTMLSelectElement
 const role=select.value
 if(roleBusy.value||target.UserId===user.value.UserId||role===target.Role){select.value=target.Role;return}
 roleBusy.value=true
 try{
  await request('/api2/admin/role',{userId:target.UserId,role})
  target.Role=role
  message.value=t('操作成功')
  await load()
 }catch(error){message.value=errorMessage(error)}
 finally{select.value=target.Role;roleBusy.value=false}
}
async function setFlag(target:any){
 if(roleBusy.value||target.UserId===user.value.UserId)return
 roleBusy.value=true
 try{await action('/api2/admin/flag',{userId:target.UserId,flag:target.Flag==='D'?'A':'D'})}
 finally{roleBusy.value=false}
}
onMounted(async()=>{try{const bootstrap=await request('/web/bootstrap');setAssistantAccount(bootstrap);if(bootstrap.Desktop){await router.replace('/note');return}user.value=bootstrap.User||{};mcpConfigured.value=bootstrap.MCP?.Configured===true;mcpDiscoveryEnabled.value=bootstrap.MCP?.DiscoveryEnabled!==false;await load()}catch(error){message.value=errorMessage(error)}})
</script>

<template>
  <div class="shell settings-shell"><Navigation admin :user="user" back-only/><main class="settings">
    <h1>{{t('系统管理')}}</h1>
    <nav class="admin-sections" role="tablist" :aria-label="t('管理页面导航')">
      <button v-for="(tab,index) in adminTabs" :id="`admin-tab-${tab.id}`" :key="tab.id" type="button" role="tab" :aria-selected="activeTab===tab.id" :aria-controls="tab.id" :tabindex="activeTab===tab.id?0:-1" @click="selectTab(tab.id)" @keydown="tabKeydown($event,index)">{{t(tab.label)}}</button>
    </nav>
    <p v-if="message&&activeTab==='user-management'" role="status">{{ message }}</p>
    <section v-show="activeTab==='user-management'" id="user-management" class="card" role="tabpanel" aria-labelledby="admin-tab-user-management" tabindex="0"><div class="user-management-head"><h2>{{t('用户管理')}}</h2><button type="button" class="primary" @click="openUserDialog">{{t('添加用户')}}</button></div>
      <form class="filter-bar" role="search" @submit.prevent="page=1;load()">
        <label class="search-field"><UiIcon name="search"/><input v-model="keywords" type="search" :placeholder="t('搜索用户')" :aria-label="t('搜索用户')"></label>
        <button type="submit" class="primary">{{t('搜索')}}</button>
        <button type="button" class="filter-reset" :disabled="!keywords" @click="keywords='';page=1;load()">{{t('清除')}}</button>
        <span class="filter-status">{{t('本页 {count} 项',{count:data.Users.length})}}</span>
      </form>
      <table><thead><tr><th>{{t('用户名')}}</th><th>{{t('邮箱')}}</th><th>{{t('角色')}}</th><th>{{t('状态')}}</th><th>{{t('操作')}}</th></tr></thead><tbody>
        <tr v-for="u in data.Users" :key="u.UserId">
          <td>{{u.Username}}</td><td>{{u.Email}}<small v-if="u.Verified" class="email-state">{{t('邮箱已验证')}}</small><button v-else type="button" class="email-state email-link" :disabled="resendBusy||u.Flag==='D'||['queued','sending'].includes(verification[u.UserId]?.state)" :title="t('重发验证邮件')" @click="resendVerification(u)">{{t('邮箱未验证')}}</button>
            <small v-if="verification[u.UserId]" class="email-state" :class="{'email-error':verification[u.UserId].state==='failed'}" role="status">{{verification[u.UserId].state==='failed'?verification[u.UserId].error:t(verification[u.UserId].state==='sent'?'验证邮件已发送':'验证邮件正在发送，请稍候。')}}</small><small v-if="u.PendingEmail" class="email-state">{{t('待验证的新邮箱')}}：{{u.PendingEmail}}</small></td>
          <td><select :value="u.Role==='admin'?'admin':'user'" :aria-label="`${u.Username} · ${t('角色')}`" :disabled="roleBusy||u.UserId===user.UserId" :title="u.UserId===user.UserId?t('不能修改自己的管理员权限'):''" @change="setRole(u,$event)"><option value="user">{{t('普通用户')}}</option><option value="admin">{{t('管理员')}}</option></select></td>
          <td><button type="button" class="status-toggle" :class="u.Flag==='D'?'is-disabled':'is-available'" :disabled="roleBusy||u.UserId===user.UserId" :aria-label="t(u.Flag==='D'?'启用用户':'禁用用户')" :title="u.UserId===user.UserId?t('不能禁用自己的账号'):`${t(u.Flag==='D'?'已禁用':'可用')} · ${t(u.Flag==='D'?'启用用户':'禁用用户')}`" @click="setFlag(u)">
            <svg viewBox="0 0 24 24" aria-hidden="true"><path v-if="u.Flag==='D'" d="m6 6 12 12M18 6 6 18"/><path v-else d="m4 12 5 5L20 6"/></svg>
          </button></td>
          <td><button type="button" @click="openPasswordReset(u)">{{t('重置密码')}}</button></td>
        </tr>
      </tbody></table>
      <PaginationBar class="user-pagination" :page="page" :has-next="data.Users.length>=20" :page-size="20" :label="t('用户分页')" @update:page="page=$event;load()"/>
      <div v-if="created" class="created-invitation" role="status">
        <p>{{created.username}} · {{created.email}}</p>
        <p v-if="created.state==='queued'||created.state==='sending'">{{t('验证邮件正在发送，请稍候。')}}</p>
        <p v-else-if="created.state==='sent'">{{t('验证邮件已发送，请用户点击链接验证邮箱并设置密码。')}}</p>
        <template v-else-if="created.state==='failed'"><p class="error">{{t('账号已创建，但验证邮件发送失败。')}} {{t(created.error)}}</p><p>{{t('请检查邮件配置。用户可通过登录页的找回密码重新获取链接，无需重复创建账号。')}}</p></template>
        <button type="button" @click="dismissInvitation">{{t('关闭')}}</button>
      </div>
    </section>
    <section v-show="activeTab==='site-settings'" id="site-settings" class="card" role="tabpanel" aria-labelledby="admin-tab-site-settings" tabindex="0"><h2>{{t('站点与邮件')}}</h2><form @submit.prevent="saveSettings" @input="settingsResult='';settingsError=''" :aria-busy="settingsSaving"><fieldset class="settings-fields" :disabled="settingsSaving||settingsSnapshot===''">
      <label>{{t('站点 URL')}}<input v-model="data.Settings.siteUrl" type="url"></label>
      <label>{{t('邮件服务器')}}<input v-model="data.Settings.emailHost"></label><label>{{t('邮件端口')}}<input v-model="data.Settings.emailPort"></label>
      <label>{{t('邮件账号')}}<input v-model="data.Settings.emailUsername"></label><label>{{t('邮件密码')}}<input v-model="data.Settings.emailPassword" type="password" :placeholder="t('留空保持原值')"></label>
      <label>{{t('邮件 SSL')}}<select v-model="data.Settings.emailSSL"><option value="1">{{t('启用')}}</option><option value="0">{{t('禁用')}}</option></select></label>
      <h3>{{t('上传限制（MB）')}}</h3>
      <label>{{t('图片')}}<input v-model="data.Settings.uploadImageSize" type="number" min="0" step="0.1"></label><label>{{t('头像')}}<input v-model="data.Settings.uploadAvatarSize" type="number" min="0" step="0.1"></label><label>{{t('附件')}}<input v-model="data.Settings.uploadAttachSize" type="number" min="0" step="0.1"></label>
      <h3>{{t('其他设置')}}</h3>
      <label>{{t('PDF 导出程序路径')}}<input v-model="data.Settings.exportPdfBinPath"></label>
      <button class="primary" :disabled="settingsSaving">{{t(settingsSaving?'正在保存…':'保存设置')}}</button>
      </fieldset>
      <p v-if="settingsResult" role="status" class="settings-saved">{{t(settingsResult)}}</p>
      <p v-if="settingsError" role="alert" class="error">{{t('设置保存失败')}}：{{settingsError}}</p>
    </form></section>
    <section v-show="activeTab==='mcp-settings'" id="mcp-settings" role="tabpanel" aria-labelledby="admin-tab-mcp-settings" tabindex="0">
    <MCPAdmin v-if="mcpConfigured" ref="mcpAdmin" :discovery-enabled="mcpDiscoveryEnabled" :active="activeTab==='mcp-settings'" />
    <section v-else class="card mcp-setup" aria-labelledby="mcp-heading">
      <h2 id="mcp-heading">{{t('MCP 服务')}}</h2>
      <p role="status">{{t('MCP 服务端配置尚未就绪。')}}</p>
      <p>{{t('MCP 默认启用。请配置加密主密钥、PostgreSQL 和 Redis，重启服务后重新检查。服务地址由管理员直接配置。')}}</p>
      <div class="mcp-setup-actions"><a href="https://github.com/gemsnote/gemsnote/blob/main/docs/development/MCP.md" target="_blank" rel="noopener noreferrer">{{t('查看 MCP 部署配置')}}</a><button type="button" :disabled="mcpChecking" @click="checkMCP">{{t(mcpChecking?'正在检查…':'重新检查')}}</button></div>
      <p v-if="mcpError" role="alert" class="error">{{mcpError}}</p>
    </section>
    </section>
    <DialogRoot :open="!!resetId" @update:open="open=>{if(!open)closePasswordReset()}">
      <DialogPortal><DialogOverlay class="dialog-overlay"/><DialogContent class="dialog dialog-surface" :aria-describedby="undefined" @escape-key-down="resetBusy&&$event.preventDefault()" @pointer-down-outside="resetBusy&&$event.preventDefault()">
        <DialogTitle>{{t('重置密码')}} · {{resetName}}</DialogTitle>
        <form @submit.prevent="resetPassword" :aria-busy="resetBusy">
          <template v-if="!resetResult">
            <p class="muted">{{t('新用户需先通过验证邮件设置密码，或由管理员在此重置密码后登录。')}}</p>
            <label>{{t('新密码')}}<input v-model="resetPwd" type="password" autocomplete="new-password" required minlength="8" :disabled="resetBusy"></label>
            <small>{{t('密码至少需要8个字符')}}</small>
            <label>{{t('确认密码')}}<input v-model="resetConfirm" type="password" autocomplete="new-password" required minlength="8" :disabled="resetBusy"></label>
          </template>
          <p v-if="resetError" class="error" role="alert">{{resetError}}</p>
          <p v-if="resetResult" role="status">{{resetResult}}</p>
          <p v-if="resetDisabled" class="error">{{t('此用户已禁用，重置密码不会启用账号。请先在用户列表中启用。')}}</p>
          <div class="choice-dialog-actions"><button type="button" :disabled="resetBusy" @click="closePasswordReset">{{t(resetResult?'关闭':'取消')}}</button><button v-if="!resetResult" type="submit" class="primary" :disabled="resetBusy">{{t(resetBusy?'处理中…':'确认重置')}}</button></div>
        </form>
      </DialogContent></DialogPortal>
    </DialogRoot>
    <dialog ref="newUserDialog" class="dialog new-user-dialog" aria-labelledby="new-user-title" @cancel.prevent="closeUserDialog">
      <h2 id="new-user-title">{{t('添加用户')}}</h2>
      <form @submit.prevent="createUser" :aria-busy="creating">
        <label>{{t('用户名')}}<input v-model.trim="username" required minlength="4" pattern="[A-Za-z0-9_\-]+" autocomplete="off" :disabled="creating" autofocus></label>
        <small>{{t('用户名至少4位，只能包含字母、数字、下划线和连字符')}}</small>
        <label>{{t('邮箱')}}<input v-model.trim="email" type="email" required :disabled="creating"></label>
        <small class="invitation-help">{{t('用户验证邮箱后自行设置密码，无需管理员指定密码。')}}</small>
        <p v-if="createError" role="alert" class="error">{{createError}}</p>
        <div class="dialog-actions"><button type="button" :disabled="creating" @click="closeUserDialog">{{t('取消')}}</button><button class="primary" :disabled="creating">{{t('创建用户')}}</button></div>
      </form>
    </dialog>
  </main></div>
</template>

<style scoped>
.admin-sections{display:flex;flex-wrap:wrap;gap:4px;margin-bottom:16px;border-bottom:1px solid var(--border)}
.admin-sections button{border:0;border-bottom:3px solid transparent;border-radius:var(--radius-sm) var(--radius-sm) 0 0;padding:10px 18px;background:transparent;color:var(--text-muted)}
.admin-sections button[aria-selected="true"]{border-bottom-color:var(--accent);background:var(--accent-soft);color:var(--accent-ink);font-weight:600}
.user-management-head{display:flex;align-items:center;justify-content:space-between;gap:16px;flex-wrap:wrap;margin-bottom:12px}
.user-management-head h2{margin:0}
.new-user-dialog{border:0;box-shadow:var(--shadow-3)}
.new-user-dialog::backdrop{background:var(--backdrop)}
.dialog-actions,.mcp-setup-actions{display:flex;align-items:center;justify-content:flex-end;gap:10px;margin-top:18px}
.mcp-setup-actions{justify-content:space-between;flex-wrap:wrap}
.card{scroll-margin-top:16px}
.settings-fields{border:0;padding:0;margin:0;min-width:0}
.settings-saved{color:var(--success);background:var(--success-soft);border-radius:6px;padding:10px;margin-bottom:0}
.email-state{display:block;margin-top:4px;overflow-wrap:anywhere}
.email-link{padding:0;border:0;background:transparent;color:var(--link);text-decoration:underline;font-size:12px;text-align:left}
.email-error{color:var(--danger)}
.status-toggle{display:inline-grid;place-items:center;width:36px;height:36px;padding:7px;background:transparent}
.status-toggle.is-available{color:var(--success)}
.status-toggle.is-disabled{color:var(--danger)}
.status-toggle svg{width:20px;height:20px;fill:none;stroke:currentColor;stroke-width:2.5;stroke-linecap:round;stroke-linejoin:round}
.invitation-help{display:block;margin-top:6px}
</style>
