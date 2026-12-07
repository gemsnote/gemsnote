<script setup lang="ts">
import {errorMessage,errorCode} from '../errors'
import {computed,nextTick,onMounted,ref,watch} from 'vue'
import {request,resolveAvatarUrl} from '../api'
import {signImageSrc} from '../signedImages'
import {language,languages,setLanguage,t} from '../i18n'
import brandMark from '../assets/gemsnote_s.png'
import {
  DropdownMenuContent, DropdownMenuItem, DropdownMenuPortal, DropdownMenuRadioGroup,
  DropdownMenuRadioItem, DropdownMenuRoot, DropdownMenuSub, DropdownMenuSubContent,
  DropdownMenuSubTrigger, DropdownMenuTrigger,
  DialogContent, DialogOverlay, DialogPortal, DialogRoot, DialogTitle,
} from 'reka-ui'
import UiIcon from './UiIcon.vue'
import {assistantAvailable,assistantOpen} from '../globalAssistant'

const props=defineProps<{admin?:boolean,user?:{Username?:string;Email?:string;Logo?:string},workspace?:boolean,collapsed?:boolean,pending?:boolean,backOnly?:boolean,desktop?:boolean}>()
const emit=defineEmits<{synced:[]}>()
const menuOpen=ref(false)
const syncSub=ref(false),languageSub=ref(false)
const logoutBusy=ref(false)
const resetPrompt=ref(false)
const aboutOpen=ref(false)
const aboutLoading=ref(false),aboutError=ref('')
const serverAboutLoading=ref(false),serverAboutError=ref('')
const aboutInfo=ref({Name:'Gemsnote',Version:'',Platform:'',Arch:'',Runtime:''})
const serverInfo=ref({server:'',version:'',app_version:'',min_version:''})
const serverApplicationVersion=computed(()=>serverInfo.value.app_version||serverInfo.value.version)
const serverAddress=location.origin
const initials=computed(()=>(props.user?.Username||props.user?.Email||t('用户')).trim().slice(0,1).toUpperCase())
const avatarSrc=ref('')
watch(()=>props.user?.Logo,async logo=>{avatarSrc.value=await signImageSrc(resolveAvatarUrl(logo||''))},{immediate:true})
// Desktop builds inject their canonical api/VERSION while compiling this
// shared SPA. It helps detect the runtime, but cached frontend assets must
// never override the running native binary's version returned by the bridge.
const packagedDesktopVersion=String(import.meta.env.VITE_GEMSNOTE_DESKTOP_VERSION||'').trim()
// The shared UI is also served by Wails through an HTTP-compatible asset
// bridge, so neither location.protocol nor generated window.go bindings are a
// reliable runtime discriminator.  The local bridge owns this endpoint and
// the server deliberately does not; use that capability as the authority.
const runtimeDesktop=ref(!!packagedDesktopVersion||location.protocol==='wails:'||!!(window as any).go?.main?.App)
const desktop=computed(()=>!!props.desktop||runtimeDesktop.value)
const syncing=ref(false)

async function loadDesktopAbout(){
  const info=await request('/api2/desktop/about')
  if(typeof info?.Version!=='string'||!info.Version)throw new Error(t('无法读取应用信息'))
  aboutInfo.value=info
  runtimeDesktop.value=true
  return info
}

function close(){menuOpen.value=false;syncSub.value=false;languageSub.value=false}
function openSync(){syncSub.value=true;languageSub.value=false}
function openLanguage(){languageSub.value=true;syncSub.value=false}
function updateNativeLanguage(value:typeof language.value){
  const setNative=(window as any).go?.main?.App?.SetLanguage
  if(typeof setNative==='function')void setNative(value)
}
function chooseLanguage(value:typeof language.value){setLanguage(value);updateNativeLanguage(value);close()}
async function showAbout(){
  close()
  aboutOpen.value=true
  aboutLoading.value=true;aboutError.value='';serverAboutError.value='';serverAboutLoading.value=desktop.value
  try{
    let localDesktop=desktop.value
    if(localDesktop)await loadDesktopAbout()
    else{
      try{await loadDesktopAbout();localDesktop=true}
      catch{/* A normal Web server has no local Desktop capability. */}
    }
    if(localDesktop){
      aboutLoading.value=false
      try{
        const info=await request('/api2/system/version')
        if(typeof info?.server!=='string'||!info.server||typeof info?.version!=='string'||!info.version||typeof info?.min_version!=='string')throw new Error(t('服务端版本信息不完整'))
        serverInfo.value=info
      }catch(e){serverAboutError.value=errorMessage(e)}
      finally{serverAboutLoading.value=false}
    }
    else{
      const info=await request('/api2/system/version')
      if(typeof info?.server!=='string'||!info.server||typeof info?.version!=='string'||!info.version||typeof info?.min_version!=='string')throw new Error(t('服务端版本信息不完整'))
      serverInfo.value=info
    }
  }
  catch(e){aboutError.value=errorMessage(e);serverAboutLoading.value=false}
  finally{aboutLoading.value=false}
}
onMounted(()=>updateNativeLanguage(language.value))
async function runSync(mode:'full'|'reset'='full'){
  if(syncing.value)return
  syncing.value=true
  close()
  if(mode==='reset'){assistantOpen.value=false;await nextTick()}
  window.dispatchEvent(new CustomEvent('sync-progress',{detail:{Stage:'start',Current:0,Total:0,Percent:0,Mode:mode}}))
  try{
    if(mode==='reset'){
      const beforeReset=(window as any).__gemsnoteBeforeReset
      if(typeof beforeReset==='function'&&!await beforeReset())throw new Error(t('本地笔记保存失败，已取消重新同步'))
      const result=await request('/web/resetSync',{confirm:true})
      if(result.AlreadyRunning){window.dispatchEvent(new CustomEvent('sync-result',{detail:{Ok:true,Full:true}}));return}
      window.dispatchEvent(new CustomEvent('sync-result',{detail:{...result,Full:true,Reset:true}}))
      const afterReset=(window as any).__gemsnoteAfterReset
      if(typeof afterReset==='function')afterReset()
      location.href='/note'
      return
    }
    const result=await request('/web/fullSync',{})
    window.dispatchEvent(new CustomEvent('sync-result',{detail:{...result,Full:true}}))
    emit('synced')
  }catch(e){
    const message=errorMessage(e)
    if(errorCode(e)!=='already syncing')window.dispatchEvent(new CustomEvent('sync-result',{detail:{Ok:false,Msg:message,Full:true,Reset:mode==='reset'}}))
  }
  finally{syncing.value=false}
}
async function runImmediateSync(){
  if(syncing.value)return
  syncing.value=true
  try{
    if(!desktop.value){
      const syncNow=(window as any).__gemsnoteSyncNow
      if(typeof syncNow==='function'&&!await syncNow())return
    }else await request('/web/sync',{})
    emit('synced')
  }catch(e){
    const message=errorMessage(e)
    if(errorCode(e)!=='already syncing')window.dispatchEvent(new CustomEvent('sync-result',{detail:{Ok:false,Msg:message,Full:false}}))
  }finally{syncing.value=false}
}
async function logout(event:MouseEvent){
  event.preventDefault()
  if(logoutBusy.value)return
  close();logoutBusy.value=true
  assistantOpen.value=false;await nextTick()
  try{
    // Persist pending editor changes locally; this is not a remote sync.
    const beforeLogout=(window as any).__gemsnoteBeforeLogout
    if(typeof beforeLogout==='function'&&!await beforeLogout())return
    await request('/web/logout',{})
    location.href='/login'
  }catch(e){
    window.dispatchEvent(new CustomEvent('sync-result',{detail:{Ok:false,Msg:errorMessage(e),Full:false}}))
  }finally{logoutBusy.value=false}
}
</script>

<template>
  <nav :class="workspace?['space-footer',{collapsed}]:'settings-nav'" :aria-label="t('全局导航')">
    <RouterLink v-if="!workspace" to="/note" class="settings-brand" :title="t('返回笔记')"><img :src="brandMark" :alt="t('珠玑笔记')"><span>{{t('珠玑笔记')}}</span></RouterLink>
    <button v-if="workspace&&desktop" class="footer-sync" :class="{'has-pending':pending}" :disabled="syncing" :aria-busy="syncing" :title="pending?t('有未同步的更改'):t('立即同步')" :aria-label="t('立即同步')" @click="runImmediateSync"><UiIcon name="refresh"/><span v-if="pending" class="sync-pending-dot" aria-hidden="true"></span></button>
    <button v-if="assistantAvailable" class="global-ai-button" :aria-label="t('AI 助手')" :title="t('AI 助手')" :aria-expanded="assistantOpen" @click="assistantOpen=!assistantOpen">AI</button>
    <RouterLink v-if="!workspace&&backOnly" to="/note" class="settings-back">{{t('返回')}}</RouterLink>
    <div v-else class="user-menu">
      <DropdownMenuRoot :open="menuOpen" :modal="false" @update:open="value=>value?menuOpen=true:close()">
        <DropdownMenuTrigger as-child>
          <button class="avatar-button" :aria-label="t('用户菜单')"><img v-if="avatarSrc" :src="avatarSrc" alt=""><span v-else>{{initials}}</span></button>
        </DropdownMenuTrigger>
        <DropdownMenuPortal>
          <DropdownMenuContent class="user-popover" align="end" :side-offset="8" :collision-padding="12">
            <DropdownMenuSub v-if="desktop" :open="syncSub" @update:open="value=>{if(value)openSync()}">
              <DropdownMenuSubTrigger class="sync-trigger" :disabled="syncing" @click="openSync">{{t('同步')}} <UiIcon name="chevron-right"/></DropdownMenuSubTrigger>
              <DropdownMenuPortal>
                <DropdownMenuSubContent class="sync-options" :aria-label="t('同步')" side="left" align="start" :side-offset="6" :collision-padding="8">
                  <DropdownMenuItem :disabled="syncing" @select="runSync('full')">{{t('完全同步')}}</DropdownMenuItem>
                  <DropdownMenuItem :disabled="syncing" @select="close();resetPrompt=true">{{t('重新同步')}}</DropdownMenuItem>
                </DropdownMenuSubContent>
              </DropdownMenuPortal>
            </DropdownMenuSub>
            <DropdownMenuItem v-if="admin&&!desktop" as-child><RouterLink to="/admin" @click="close">{{t('管理')}}</RouterLink></DropdownMenuItem>
            <DropdownMenuItem as-child><RouterLink to="/member" @click="close">{{t('账号')}}</RouterLink></DropdownMenuItem>
            <DropdownMenuSub :open="languageSub" @update:open="value=>{if(value)openLanguage()}">
              <DropdownMenuSubTrigger class="language-trigger" @click="openLanguage">{{t('语言')}} <UiIcon name="chevron-right"/></DropdownMenuSubTrigger>
              <DropdownMenuPortal>
                <DropdownMenuSubContent class="language-options" :aria-label="t('语言')" side="left" align="start" :side-offset="6" :collision-padding="8">
                  <DropdownMenuRadioGroup :model-value="language" @update:model-value="value=>chooseLanguage(String(value) as typeof language)">
                    <DropdownMenuRadioItem v-for="item in languages" :key="item.code" :value="item.code">
                      <span>{{item.name}}</span><UiIcon v-if="language===item.code" name="check"/>
                    </DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                </DropdownMenuSubContent>
              </DropdownMenuPortal>
            </DropdownMenuSub>
            <DropdownMenuItem class="about-trigger" @select="showAbout">{{t('关于')}}</DropdownMenuItem>
            <DropdownMenuItem as-child><a href="/api2/logout" @click="logout">{{t('退出')}}</a></DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenuRoot>
    </div>
  </nav>
  <DialogRoot v-if="resetPrompt" :open="resetPrompt" @update:open="value=>resetPrompt=value">
    <DialogPortal>
      <DialogOverlay class="dialog-overlay"/>
      <DialogContent class="choice-dialog dialog-surface" :aria-label="t('重新同步')">
        <DialogTitle as-child><h2>{{t('重新同步')}}</h2></DialogTitle>
        <p>{{t('将删除当前账户的全部本地数据，从服务端重新下载。未上传的本地修改会永久丢失。是否继续？')}}</p>
        <div class="choice-dialog-actions">
          <button @click="resetPrompt=false">{{t('取消')}}</button>
          <button class="primary" @click="resetPrompt=false;runSync('reset')">{{t('确认重新同步')}}</button>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
  <DialogRoot v-if="aboutOpen" :open="aboutOpen" @update:open="value=>aboutOpen=value">
    <DialogPortal>
      <DialogOverlay class="dialog-overlay"/>
      <DialogContent class="choice-dialog about-dialog dialog-surface" :aria-label="t('关于珠玑笔记')">
        <DialogTitle class="visually-hidden">{{t('关于珠玑笔记')}}</DialogTitle>
        <img :src="brandMark" :alt="t('珠玑笔记')">
        <h2>{{t('珠玑笔记')}}</h2>
        <p>{{t('日积字句，终得珠玑。')}}</p>
        <p v-if="aboutLoading" role="status">{{t('正在加载…')}}</p>
        <p v-else-if="aboutError" class="error" role="alert">{{t('无法读取应用信息')}}: {{aboutError}}</p>
        <dl v-else-if="desktop">
          <div><dt>{{t('客户端版本')}}</dt><dd>{{aboutInfo.Version||'—'}}</dd></div>
          <div><dt>{{t('平台')}}</dt><dd>{{aboutInfo.Platform}} / {{aboutInfo.Arch}}</dd></div>
          <div><dt>{{t('运行环境')}}</dt><dd>{{aboutInfo.Runtime}}</dd></div>
          <div><dt>{{t('服务端版本')}}</dt><dd v-if="serverAboutLoading">{{t('正在加载…')}}</dd><dd v-else-if="serverAboutError" :title="serverAboutError">{{t('无法读取服务端版本')}}</dd><dd v-else>{{serverApplicationVersion}}</dd></div>
        </dl>
        <dl v-else>
          <div><dt>{{t('服务端名称')}}</dt><dd>{{serverInfo.server}}</dd></div>
          <div><dt>{{t('服务端版本')}}</dt><dd>{{serverApplicationVersion}}</dd></div>
          <div><dt>{{t('服务器地址')}}</dt><dd>{{serverAddress}}</dd></div>
          <div><dt>{{t('最低客户端版本')}}</dt><dd>{{serverInfo.min_version||t('未限制')}}</dd></div>
        </dl>
        <div class="choice-dialog-actions"><button v-if="aboutError||serverAboutError" @click="showAbout">{{t('重试')}}</button><button class="primary" @click="aboutOpen=false">{{t('关闭')}}</button></div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.global-ai-button{display:inline-grid;place-items:center;flex:none;width:38px;height:38px;padding:0;border:1px solid var(--chrome-border);border-radius:50%;background:var(--surface-3);color:var(--accent-ink);font-size:13px;font-weight:700;cursor:pointer}
.global-ai-button[aria-expanded=true]{background:var(--accent);color:var(--accent-contrast)}
.settings-nav .global-ai-button{margin-left:10px}
</style>
