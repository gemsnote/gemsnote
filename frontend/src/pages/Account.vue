<script setup lang="ts">
import {errorMessage} from '../errors'
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import {useRoute,useRouter} from 'vue-router'
import { request, upload, resolveAvatarUrl } from '../api'
import { signImageSrc } from '../signedImages'
import Navigation from '../components/Navigation.vue'
import EmailVerification from '../components/EmailVerification.vue'
import FeedbackMessage from '../components/FeedbackMessage.vue'
import AIProfiles from '../components/AIProfiles.vue'
import MCPServices from '../components/MCPServices.vue'
import UiIcon from '../components/UiIcon.vue'
import {setAssistantAccount} from '../globalAssistant'
import { DialogContent, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { themeMode, setThemeMode } from '../theme'
import {confirmAction} from '../dialogs'
import {t} from '../i18n'

type GroupUser = { UserId: string; Username: string; Email: string }
type Group = { GroupId: string; UserId: string; Title: string; Users?: GroupUser[] }

const user = ref<any>({})
const route=useRoute(),router=useRouter()
const accountTabs=[{id:'profile',label:'用户信息'},{id:'appearance',label:'外观配置'},{id:'ai',label:'AI 配置'}] as const
const activeTab=computed(()=>accountTabs.find(tab=>route.hash===`#${tab.id}`)?.id||'profile')
function selectTab(id:string){return router.replace({hash:`#${id}`})}
async function tabKeydown(event:KeyboardEvent,index:number){
 let target=index
 if(event.key==='ArrowRight')target=(index+1)%accountTabs.length
 else if(event.key==='ArrowLeft')target=(index+accountTabs.length-1)%accountTabs.length
 else if(event.key==='Home')target=0
 else if(event.key==='End')target=accountTabs.length-1
 else return
 event.preventDefault();await selectTab(accountTabs[target].id);await nextTick();document.getElementById(`account-tab-${accountTabs[target].id}`)?.focus()
}
const admin = ref(false)
const aiConfigured = ref(false)
const mcpConfigured = ref(false)
const mcpProbeSupported=ref(false)
async function openDesktopMCP(){try{const result=await request("/ai/capabilities");mcpConfigured.value=result.MCP?.Configured===true;if(!mcpConfigured.value)throw new Error("mcpUnavailable")}catch(e){showError("mcp",e)}}
const aiProbeSupported=ref(false)
async function openDesktopAI(){try{const result=await request('/ai/capabilities');aiConfigured.value=result.AI?.Configured===true;if(!aiConfigured.value)throw new Error('aiUnavailable')}catch(e){showError('ai',e)}}
type Feedback = { text: string; error: boolean }
const feedback = ref<Record<string, Feedback | undefined>>({})
const username = ref('')
const serverAddress = ref('')
const oldPwd = ref('')
const pwd = ref(''), confirmPwd = ref(''), passwordError = ref('')
const usernameSaving = ref(false), passwordSaving = ref(false), avatarUploading = ref(false)
const avatarInput = ref<HTMLInputElement>()
const avatarSrc = ref('')
watch(() => user.value.Logo, async logo => { avatarSrc.value = await signImageSrc(resolveAvatarUrl(logo || '')) }, { immediate: true })
const groups = ref<Group[]>([])
const groupDialogOpen = ref(false), expandedGroup = ref('')
const themeOptions = computed(() => [
  { value: 'system' as const, label: t('跟随系统'), hint: t('随操作系统的浅色或深色自动切换') },
  { value: 'light' as const, label: t('浅色'), hint: t('始终使用浅色界面') },
  { value: 'dark' as const, label: t('深色'), hint: t('始终使用深色界面') },
])
function openGroupDialog() { newGroupTitle.value = ''; clearMessage('groups'); groupDialogOpen.value = true }
function closeGroupDialog() { groupDialogOpen.value = false; newGroupTitle.value = ''; clearMessage('groups') }
function toggleGroup(group: Group) { expandedGroup.value = expandedGroup.value === group.GroupId ? '' : group.GroupId }
const newGroupTitle = ref('')
const addUserIdentities = ref<Record<string, string>>({})
const editingGroupId = ref('')
const editingGroupTitle = ref('')

function setMessage(scope: string, text: string, error = false) { feedback.value[scope] = { text, error } }
function clearMessage(scope: string) { delete feedback.value[scope] }
function showError(scope: string, error: unknown) { setMessage(scope, errorMessage(error), true) }
function owned(group: Group) { return group.UserId === user.value.UserId }
async function loadGroups() {
  clearMessage('groupsLoad')
  try {
    const result = await request<Group[]>('/web/groups')
    if (!Array.isArray(result)) throw new Error(t('分组接口返回的数据格式不正确'))
    groups.value = result
  } catch (error) { showError('groupsLoad', error) }
}

async function refreshEmail() {
  if(!user.value.UserId)return
  clearMessage('email')
  try {
    const profile=await request('/user/info')
    if(profile.UserId===user.value.UserId){
      user.value.Email=profile.Email;user.value.Verified=profile.Verified
      if('PendingEmail' in profile)user.value.PendingEmail=profile.PendingEmail
    }
  }catch(error){showError('email',error)}
}
onMounted(()=>window.addEventListener('focus',refreshEmail))
onUnmounted(()=>window.removeEventListener('focus',refreshEmail))
onMounted(async () => {
  try {
    const bootstrap = await request('/web/bootstrap')
    setAssistantAccount(bootstrap)
    if (!bootstrap.User) { location.href = '/login'; return }
    user.value = bootstrap.User; username.value = bootstrap.User.Username; admin.value = bootstrap.IsAdmin
    serverAddress.value = bootstrap.Desktop ? bootstrap.Host || '' : location.origin
    aiConfigured.value = bootstrap.AI?.Configured === true
    mcpConfigured.value = bootstrap.MCP?.Configured === true
    mcpProbeSupported.value=bootstrap.Desktop&&bootstrap.MCP?.ProbeSupported===true
    aiProbeSupported.value=bootstrap.Desktop&&bootstrap.AI?.ProbeSupported===true
    await loadGroups()
  } catch (error) { showError('page', error) }
})

async function updateUsername() {
  if (usernameSaving.value) return
  usernameSaving.value = true; clearMessage('username')
  try {
    const value = username.value.trim()
    await request('/user/updateUsername', { username: value })
    user.value.Username = value; username.value = value; setMessage('username', t('已更新'))
  } catch (error) { showError('username', error) }
  finally { usernameSaving.value = false }
}
async function updatePassword() {
  if (passwordSaving.value) return
  passwordError.value = ''
  if (pwd.value !== confirmPwd.value) { passwordError.value = t('两次输入的密码不一致'); return }
  passwordSaving.value = true
  try {
    await request('/user/updatePwd', { oldPwd: oldPwd.value, pwd: pwd.value })
    oldPwd.value = ''; pwd.value = ''; confirmPwd.value = ''
    await request('/web/logout', {})
    location.href = '/login'
  } catch (error) { passwordError.value = errorMessage(error) }
  finally { passwordSaving.value = false }
}
async function avatar(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = '' // Allow selecting the same file again after a failed upload.
  if (!file || avatarUploading.value) return
  avatarUploading.value = true; clearMessage('avatar')
  try { const result = await upload('/file/uploadAvatar', file); user.value.Logo = resolveAvatarUrl(result.Id); setMessage('avatar', t('头像已更新')) } catch (error) { showError('avatar', error) }
  finally { avatarUploading.value = false }
}
async function addGroup() {
  clearMessage('groups')
  const title = newGroupTitle.value.trim()
  if (!title) { setMessage('groups', t('请输入分组名称'), true); return }
  try { await request('/member/group/addGroup', { title }); groupDialogOpen.value = false; newGroupTitle.value = ''; setMessage('groups', t('分组已创建')); await loadGroups() } catch (error) { showError('groups', error) }
}
function startRename(group: Group) { clearMessage(`group:${group.GroupId}`); editingGroupId.value = group.GroupId; editingGroupTitle.value = group.Title }
async function renameGroup(group: Group) {
  const scope = `group:${group.GroupId}`
  clearMessage(scope)
  const title = editingGroupTitle.value.trim()
  if (!title) { setMessage(scope, t('请输入分组名称'), true); return }
  try { await request('/member/group/updateGroupTitle', { groupId: group.GroupId, title }); editingGroupId.value = ''; setMessage(scope, t('分组名称已更新')); await loadGroups() } catch (error) { showError(scope, error) }
}
async function deleteGroup(group: Group) {
  if (!await confirmAction(t('确定删除分组“{name}”吗？', {name:group.Title}))) return
  const scope = `group:${group.GroupId}`
  clearMessage(scope)
  try { await request('/member/group/deleteGroup', { groupId: group.GroupId }); clearMessage(scope); setMessage('groups', t('分组已删除')); await loadGroups() } catch (error) { showError(scope, error) }
}
async function addUser(group: Group) {
  const scope = `group:${group.GroupId}`
  clearMessage(scope)
  const memberIdentity = (addUserIdentities.value[group.GroupId] || '').trim()
  if (!memberIdentity) { setMessage(scope, t('请输入用户名或邮箱'), true); return }
  try { await request('/member/group/addUser', { groupId: group.GroupId, email: memberIdentity }); addUserIdentities.value[group.GroupId] = ''; setMessage(scope, t('用户已加入分组')); await loadGroups() } catch (error) { showError(scope, error) }
}
async function deleteUser(group: Group, member: GroupUser) {
  if (!await confirmAction(t('确定将 {name} 移出此分组吗？', {name:member.Email || member.Username}))) return
  const scope = `group:${group.GroupId}`
  clearMessage(scope)
  try { await request('/member/group/deleteUser', { groupId: group.GroupId, userId: member.UserId }); setMessage(scope, t('用户已移出分组')); await loadGroups() } catch (error) { showError(scope, error) }
}
</script>

<template>
  <div class="shell settings-shell">
    <Navigation :admin="admin" :user="user" back-only />
    <main class="settings">
      <h1>{{t('账号管理')}}</h1><FeedbackMessage :feedback="feedback.page" />
      <div class="account-tabs" role="tablist" :aria-label="t('账号管理')">
        <button v-for="(tab,index) in accountTabs" :id="`account-tab-${tab.id}`" :key="tab.id" type="button" role="tab" :aria-selected="activeTab===tab.id" :aria-controls="`account-panel-${tab.id}`" :tabindex="activeTab===tab.id?0:-1" @click="selectTab(tab.id)" @keydown="tabKeydown($event,index)">{{t(tab.label)}}</button>
      </div>
      <div v-show="activeTab==='profile'" id="account-panel-profile" role="tabpanel" aria-labelledby="account-tab-profile">
      <label v-if="serverAddress" class="server-address">{{t('服务器地址')}}<input :value="serverAddress" :title="serverAddress" readonly></label>
      <section class="card profile-card">
        <h2>{{t('个人资料')}}</h2>
        <button type="button" class="profile-avatar" :disabled="avatarUploading" :aria-busy="avatarUploading" :aria-label="t('更换头像')" :title="t('更换头像')" @click="avatarInput?.click()">
          <img v-if="avatarSrc" :src="avatarSrc" :alt="t('当前头像')">
          <span v-else>{{ (user.Username || user.Email || '?').slice(0, 1).toUpperCase() }}</span>
        </button>
        <input ref="avatarInput" type="file" hidden accept="image/*" :disabled="avatarUploading" :aria-label="t('更换头像')" @change="avatar">
        <FeedbackMessage :feedback="feedback.avatar" />
        <form @submit.prevent="updateUsername">
          <label for="account-username">{{t('用户名')}}</label>
          <div class="username-row">
            <input id="account-username" v-model="username" required autocomplete="username" :disabled="usernameSaving">
            <button class="username-save" :disabled="usernameSaving" :aria-label="t('更新用户名')" :title="t('更新用户名')">
              <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h12l4 4v12a2 2 0 0 1-2 2Z"/><path d="M17 21v-8H7v8M7 3v5h9"/></svg>
            </button>
          </div>
        </form>
        <FeedbackMessage :feedback="feedback.username" />
        <EmailVerification v-if="user.UserId" :user-id="user.UserId" :current-email="user.Email" :verified="!!user.Verified" :pending-email="user.PendingEmail" @pending="user.PendingEmail=$event"/>
        <FeedbackMessage :feedback="feedback.email" />
      </section>
      <section class="card password-card">
        <h2>{{t('修改密码')}}</h2>
        <form @submit.prevent="updatePassword">
          <label>{{t('原密码')}}<input v-model="oldPwd" type="password" autocomplete="current-password" required :disabled="passwordSaving"></label>
          <label>{{t('新密码')}}<input v-model="pwd" type="password" autocomplete="new-password" required :disabled="passwordSaving" @input="passwordError=''"></label>
          <label>{{t('确认新密码')}}<input v-model="confirmPwd" type="password" autocomplete="new-password" required :disabled="passwordSaving" :aria-invalid="!!passwordError" :aria-describedby="passwordError?'password-error':undefined" @input="passwordError=''"></label>
          <button class="primary" :disabled="passwordSaving">{{t('修改并重新登录')}}</button>
          <FeedbackMessage id="password-error" :feedback="passwordError ? {text: passwordError, error: true} : undefined" />
        </form>
      </section>
      <section class="card groups">
        <div class="card-head"><div><h2>{{t('用户分组')}}</h2><p class="muted">{{t('将已有账号加入分组后，可在分享笔记或笔记本时选择整个分组。')}}</p></div><button class="primary" @click="openGroupDialog">{{t('新建分组')}}</button></div>
        <FeedbackMessage :feedback="feedback.groups" />
        <FeedbackMessage :feedback="feedback.groupsLoad" />
        <p v-if="!groups.length" class="muted">{{t('尚无分组。')}}</p>
        <div class="group-list">
          <article v-for="group in groups" :key="group.GroupId" class="group" :class="{open:expandedGroup===group.GroupId}">
            <header>
              <h3 class="group-heading"><button class="group-toggle" type="button" :aria-expanded="expandedGroup===group.GroupId" :aria-controls="`group-members-${group.GroupId}`" @click="toggleGroup(group)"><UiIcon :name="expandedGroup===group.GroupId?'chevron-down':'chevron-right'"/><span>{{group.Title}}</span></button></h3>
              <span class="muted">{{group.Users?.length||0}} {{t('位成员')}}</span>
              <span v-if="!owned(group)" class="muted">{{t('（他人分组）')}}</span>
              <div v-if="owned(group)&&editingGroupId!==group.GroupId" class="actions">
                <button class="icon-button" :title="t('改名')" :aria-label="`${t('改名')} · ${group.Title}`" @click="startRename(group)"><UiIcon name="edit"/></button>
                <button class="icon-button danger" :title="t('删除')" :aria-label="`${t('删除')} · ${group.Title}`" @click="deleteGroup(group)"><UiIcon name="delete"/></button>
              </div>
              <form v-if="editingGroupId===group.GroupId" class="inline-form rename-form" @submit.prevent="renameGroup(group)"><input v-model="editingGroupTitle" maxlength="100" :aria-label="t('分组名称')"><button class="icon-button" type="submit" :title="t('保存')" :aria-label="t('保存')"><UiIcon name="check"/></button><button class="icon-button" type="button" :title="t('取消')" :aria-label="t('取消')" @click="editingGroupId=''"><UiIcon name="close"/></button></form>
            </header>
            <div v-if="expandedGroup===group.GroupId" :id="`group-members-${group.GroupId}`" class="group-body">
              <ul v-if="group.Users?.length" class="members"><li v-for="member in group.Users" :key="member.UserId"><span>{{member.Username||member.Email}}</span><span class="muted">{{member.Email}}</span><button v-if="owned(group)" class="icon-button danger" :title="t('移除')" :aria-label="`${t('移除')} ${member.Username||member.Email}`" @click="deleteUser(group,member)"><UiIcon name="close"/></button></li></ul>
              <p v-else class="muted">{{t('暂无成员。')}}</p>
              <form v-if="owned(group)" class="inline-form add-member" @submit.prevent="addUser(group)"><input v-model="addUserIdentities[group.GroupId]" type="text" autocomplete="off" autocapitalize="none" :spellcheck="false" :placeholder="t('已有用户的用户名或邮箱')" :aria-label="`${group.Title} · ${t('已有用户的用户名或邮箱')}`"><button>{{t('添加用户')}}</button></form>
              <FeedbackMessage :feedback="feedback[`group:${group.GroupId}`]" />
            </div>
          </article>
        </div>
        <DialogRoot :open="groupDialogOpen" @update:open="value=>{if(!value)closeGroupDialog()}">
          <DialogPortal>
            <DialogOverlay class="dialog-overlay"/>
            <DialogContent class="choice-dialog dialog-surface" :aria-label="t('新建分组')">
              <DialogTitle as-child><h2>{{t('新建分组')}}</h2></DialogTitle>
              <form @submit.prevent="addGroup">
                <label>{{t('分组名称')}}<input v-model="newGroupTitle" maxlength="100" :aria-label="t('新分组名称')" required></label>
                <FeedbackMessage :feedback="feedback.groups" />
                <div class="choice-dialog-actions"><button type="button" @click="closeGroupDialog">{{t('取消')}}</button><button class="primary">{{t('创建')}}</button></div>
              </form>
            </DialogContent>
          </DialogPortal>
        </DialogRoot>
      </section>
      </div>
      <div v-show="activeTab==='appearance'" id="account-panel-appearance" role="tabpanel" aria-labelledby="account-tab-appearance">
        <section class="card appearance-card">
          <h2>{{t('外观')}}</h2>
          <p class="muted">{{t('主题会立即生效，并且只保存在这台设备上。')}}</p>
          <div class="theme-options" role="radiogroup" :aria-label="t('主题')">
            <label v-for="option in themeOptions" :key="option.value" class="theme-option" :class="{selected:themeMode===option.value}">
              <input type="radio" name="gemsnote-theme" :value="option.value" :checked="themeMode===option.value" @change="setThemeMode(option.value)">
              <span><b>{{option.label}}</b><small>{{option.hint}}</small></span>
            </label>
          </div>
        </section>
      </div>
      <div v-show="activeTab==='ai'" id="account-panel-ai" role="tabpanel" aria-labelledby="account-tab-ai">
      <AIProfiles v-if="aiConfigured" />
      <MCPServices v-if="mcpConfigured" />
      <section v-else-if="mcpProbeSupported" class="card"><h2>MCP</h2><button @click="openDesktopMCP">{{t('MCP 服务')}}</button><FeedbackMessage :feedback="feedback.mcp" /></section>
      <section v-if="!aiConfigured&&aiProbeSupported"><button @click="openDesktopAI">{{t('AI 模型配置')}}</button><FeedbackMessage :feedback="feedback.ai"/></section>
      <p v-if="!aiConfigured&&!aiProbeSupported&&!mcpConfigured&&!mcpProbeSupported" class="muted">{{t('服务端尚未启用 AI 或 MCP 服务。')}}</p>
      </div>
    </main>
  </div>
</template>

<style scoped>
.account-tabs {display:flex;gap:6px;flex-wrap:wrap;border-bottom:1px solid var(--border);margin-bottom:16px;padding-bottom:6px}
.account-tabs button {border:0;background:transparent;color:var(--text-muted);padding:9px 14px;border-radius:var(--radius-sm);cursor:pointer}
.account-tabs button[aria-selected="true"] {background:var(--accent-soft-2);color:var(--accent-ink);font-weight:600}
.profile-avatar { display: grid; place-items: center; width: 72px; height: 72px; padding: 0; border-radius: 50%; overflow: hidden; background: var(--surface-3); color: var(--accent-ink); font-size: 28px }
.profile-avatar img { width: 100%; height: 100%; object-fit: cover }
.username-row { display: flex; align-items: stretch; gap: .5rem }
.username-row input { flex: 1; min-width: 0 }
.username-save { display: grid; place-items: center; flex: 0 0 44px; padding: 8px }
label[for="account-username"] { margin-bottom: 8px }
.inline-form, .actions { display: flex; align-items: center; gap: .5rem; flex-wrap: wrap }
.card-head { display: flex; align-items: flex-start; gap: 16px; flex-wrap: wrap }
.card-head h2 { margin: 0 }
.card-head p { margin: 4px 0 0 }
.card-head > button { margin-left: auto; flex: none }
.group-list { margin-top: 6px }
.group { border-bottom: 1px solid var(--border-soft) }
.group:last-child { border-bottom: 0 }
.group header { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 8px 0 }
.group-heading { margin: 0; font-size: 14px; font-weight: 600; min-width: 0 }
.group-toggle { display: inline-flex; align-items: center; gap: 6px; padding: 4px 6px; margin-left: -6px; border: 0; background: transparent; border-radius: var(--radius-sm); font: inherit; color: inherit; cursor: pointer; text-align: left }
.group-toggle:hover { background: var(--surface-hover) }
.group-toggle .ui-icon { width: 14px; height: 14px; color: var(--text-muted) }
.group-toggle span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
.group header > .muted { font-size: 11.5px }
.actions { display: flex; align-items: center; gap: 2px; margin-left: auto }
.actions .icon-button { min-width: 28px; padding: 4px; color: var(--text-muted) }
.actions .icon-button:hover { color: var(--text) }
.rename-form { flex: 1; min-width: 240px }
.rename-form input { flex: 1; min-width: 0; height: 32px; padding: 0 9px; font-size: 13px }
.group-body { padding: 0 0 10px 20px }
.members { list-style: none; padding: 0; margin: 4px 0 8px }
.members li { display: flex; align-items: center; gap: 10px; padding: 5px 0; font-size: 13px }
.members .muted { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
.members .icon-button { min-width: 26px; padding: 3px; color: var(--text-muted) }
.members .icon-button:hover { color: var(--danger) }
.add-member input { height: 32px; padding: 0 9px; font-size: 13px }
.danger { color: var(--danger) }
.theme-options { display: grid; gap: 8px; margin-top: 12px; max-width: 520px }
.theme-option {
  display: flex; align-items: flex-start; gap: 10px; margin: 0; padding: 10px 12px;
  border: 1px solid var(--border); border-radius: var(--radius-md); cursor: pointer;
  transition: background-color var(--dur-1) var(--ease), border-color var(--dur-1) var(--ease);
}
.theme-option:hover { background: var(--surface-hover) }
.theme-option.selected { border-color: var(--accent); background: var(--accent-soft-2) }
.theme-option input { width: auto; margin: 3px 0 0; flex: none }
.theme-option b { display: block; font-size: 13px; font-weight: 600 }
.theme-option small { display: block; margin-top: 2px; font-size: 11.5px; color: var(--text-muted) }
</style>
