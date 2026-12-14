<script setup lang="ts">
import {computed,nextTick,onMounted,onBeforeUnmount,ref,watch} from 'vue'
import {type Params} from '../api'
import {captureAIClient} from '../ai'
import {language} from '../i18n'
import {errorMessage} from '../errors'
import {confirmAction} from '../dialogs'
import {aiProviders,profileProvider} from '../aiProviders'
import UiIcon from './UiIcon.vue'

type ModelCapability={id:string;reasoningLevels:string[];source:string}
type ReasoningRule={pattern:string;hosts?:string[];reasoningLevels:string[]}
type Protocol={id:string;label:string;defaultBaseUrl:string;reasoningLevels:string[];models?:ModelCapability[];reasoningRules?:ReasoningRule[]}
type ProfileLimits={dailyRequests:number;concurrentRequests:number;maxRounds:number;timeoutSeconds:number;maxOutputTokens:number}
type Profile={id:string;label:string;apiStyle:string;model:string;baseUrl:string;useProxy:boolean;reasoning:string;contextLimit:number;default:boolean;version:number;hasKey:boolean;limits:ProfileLimits}
const unlimited=():ProfileLimits=>({dailyRequests:0,concurrentRequests:0,maxRounds:0,timeoutSeconds:0,maxOutputTokens:0})
const quotaFields=computed(()=>[
 {key:'dailyRequests' as const,label:tr('每日模型请求上限','Daily model requests')},
 {key:'concurrentRequests' as const,label:tr('同时模型请求上限','Concurrent model requests')},
 {key:'maxRounds' as const,label:tr('单次任务模型请求上限','Model requests per task')},
 {key:'timeoutSeconds' as const,label:tr('单次模型请求超时（秒）','Model request timeout (seconds)')},
 {key:'maxOutputTokens' as const,label:tr('单次最大输出 Tokens','Maximum output tokens per request')},
])
const client=captureAIClient(),request=client.request
onBeforeUnmount(()=>{client.close();apiKey.value=''})
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const protocols=ref<Protocol[]>([]), proxyConfigured=ref(false)
const profiles=ref<Profile[]>([]), busy=ref(false), message=ref(''), failed=ref(false), apiKey=ref('')
const fresh=():Profile=>({id:'',label:'',apiStyle:protocols.value[0]?.id||'',model:'',baseUrl:protocols.value[0]?.defaultBaseUrl||'',useProxy:false,reasoning:protocols.value[0]?.reasoningLevels[0]||'default',contextLimit:32768,default:false,version:0,hasKey:false,limits:unlimited()})
const draft=ref(fresh())
const dialog=ref(false),providerId=ref('openai')
const dialogElement=ref<HTMLDialogElement>()
watch(dialog,async open=>{if(open){await nextTick();dialogElement.value?.showModal()}})
const provider=computed(()=>aiProviders.find(p=>p.id===providerId.value)!)
const candidates=computed(()=>provider.value.id==='custom'?[]:provider.value.models.length?provider.value.models:selectedProtocol.value?.models?.map(m=>m.id)||[])
function changeProvider(){draft.value.apiStyle=provider.value.style;draft.value.baseUrl=provider.value.url;draft.value.model='';draft.value.reasoning=provider.value.style==='anthropic-messages'?'off':'default'}
function close(){dialog.value=false;apiKey.value=''}
function add(){reset();providerId.value='openai';changeProvider();dialog.value=true;message.value=''}
async function load(){profiles.value=(await request('/ai/profiles')).Profiles}
onMounted(()=>perform(async()=>{const caps=await request('/ai/capabilities');protocols.value=caps.AI.Protocols;proxyConfigured.value=caps.AI.ProxyConfigured===true;await load();reset()}))
const selectedProtocol=computed(()=>protocols.value.find(p=>p.id===draft.value.apiStyle))
const levels=computed(()=>{
 const protocol=selectedProtocol.value
 const model=draft.value.model.trim()
 const exact=protocol?.models?.find(candidate=>candidate.id===model)
 if(exact)return exact.reasoningLevels
 const familyId=(model.toLowerCase().split('/').pop()||'').replace(/-\d{4}-\d{2}-\d{2}$/,'')
 let host=''
 try{host=new URL(draft.value.baseUrl.trim()).hostname}catch{}
 return protocol?.reasoningRules?.find(rule=>
  (!rule.hosts?.length||rule.hosts.includes(host))&&new RegExp(rule.pattern).test(familyId)
 )?.reasoningLevels||protocol?.reasoningLevels||[]
})
watch(levels,options=>{if(!options.includes(draft.value.reasoning))draft.value.reasoning=options[0]||''})
const levelLabel=(level:string)=>(({default:tr('模型默认','Model default'),off:tr('关闭','Off'),none:tr('关闭','Off'),on:tr('开启','On'),minimal:tr('最低','Minimal'),low:tr('低','Low'),medium:tr('中','Medium'),high:tr('高','High'),xhigh:tr('极高','Extra high'),max:tr('最高','Maximum')} as Record<string,string>)[level]||level)
function edit(p:Profile){draft.value={...p,useProxy:p.useProxy===true,limits:{...unlimited(),...p.limits}};providerId.value=profileProvider(p).id;apiKey.value='';message.value='';dialog.value=true}
function reset(){draft.value=fresh();apiKey.value=''}
async function perform(action:()=>Promise<void>){if(busy.value)return;busy.value=true;message.value='';failed.value=false;try{await action()}catch(e){message.value=errorMessage(e);failed.value=true}finally{busy.value=false}}
async function save(){await perform(async()=>{
 const p=draft.value, payload:Params={...p};if(apiKey.value)payload.apiKey=apiKey.value
 await request(p.id?`/ai/profiles/${p.id}`:'/ai/profiles',payload,{method:p.id?'PATCH':'POST'})
 apiKey.value='';await load();reset();close();message.value=tr('模型配置已保存','Model configuration saved')
})}
async function remove(p:Profile){if(!await confirmAction(tr('删除此模型配置及其密钥？','Delete this model configuration and its key?')))return;await perform(async()=>{await request(`/ai/profiles/${p.id}`,{version:p.version},{method:'DELETE'});await load();reset();close()})}
</script>

<template>
 <section class="ai-profiles">
  <h2>{{tr('AI 模型配置','AI model configurations')}}</h2>
  <button :disabled="busy||!protocols.length" @click="add">{{tr('添加','Add')}}</button>
  <ul><li v-for="p in profiles" :key="p.id"><button class="profile-row" :disabled="busy" @click="edit(p)"><span>{{p.label}}<UiIcon v-if="p.default" name="star" filled class="inline"/></span><span>{{profileProvider(p).name}}</span><span>{{p.model}}</span></button></li></ul>
  <Teleport to="body"><dialog v-if="dialog" ref="dialogElement" class="ai-profile-dialog" :aria-label="draft.id?tr('编辑模型','Edit model'):tr('新增模型','Add model')" @cancel.prevent="!busy&&close()"><form @submit.prevent="save">
   <fieldset :disabled="busy||!protocols.length">
    <legend>{{draft.id?tr('编辑模型','Edit model'):tr('新增模型','Add model')}}</legend>
    <label>{{tr('配置名','Configuration name')}}<input v-model="draft.label" required maxlength="100"></label>
    <label>{{tr('供应商','Provider')}}<select v-model="providerId" @change="changeProvider"><option v-for="p in aiProviders" :key="p.id" :value="p.id">{{p.name}}</option></select></label>
    <label>{{tr('模型 ID','Model ID')}}<input v-model="draft.model" :list="providerId==='custom'?undefined:'ai-profile-model-candidates'" required maxlength="200" autocomplete="off"><datalist id="ai-profile-model-candidates"><option v-for="m in candidates" :key="m" :value="m" /></datalist></label>
    <label>{{tr('思考模式','Reasoning mode')}}<select v-model="draft.reasoning"><option v-for="level in levels" :key="level" :value="level">{{levelLabel(level)}}</option></select></label>
    <label>{{tr('API 地址（含版本路径）','API base URL (including version path)')}}<input v-model="draft.baseUrl" type="url" required></label>
    <label class="default"><input v-model="draft.useProxy" type="checkbox" :disabled="!proxyConfigured&&!draft.useProxy">{{tr('使用服务端代理','Use server proxy')}}</label>
    <p v-if="!proxyConfigured" class="muted">{{tr('服务端尚未配置 AI 代理。','The server has no AI proxy configured.')}}</p>
    <label>{{draft.hasKey?tr('替换密钥（留空保留）','Replacement key (leave blank to keep)'):tr('API 密钥','API key')}}<input v-model="apiKey" type="password" :required="!draft.hasKey" autocomplete="new-password" maxlength="16384"></label>
    <label>{{tr('上下文上限','Context limit')}}<input v-model.number="draft.contextLimit" type="number" min="1024" max="2000000" required></label>
    <p class="muted">{{tr('接近上下文容量时自动压缩模型历史，界面聊天记录仍保留。','Model history is compressed automatically near the context window; visible chat messages are retained.')}}</p>
    <details><summary>{{tr('运行限额（仅对本配置生效）','Runtime limits (this configuration only)')}}</summary>
     <label v-for="field in quotaFields" :key="field.key">{{field.label}}<input v-model.number="draft.limits[field.key]" type="number" min="0" step="1" required :max="field.key==='maxOutputTokens'?draft.contextLimit-1:undefined"></label>
     <p class="muted">{{tr('0 表示不设置该项限额；输出为 0 时使用供应商默认值，要求指定输出上限的协议按上下文容量分配。按 UTC 日期计每日次数，包含自动压缩的模型请求。','0 disables the limit. Output 0 uses provider defaults; protocols requiring a value allocate output from the context window. Daily requests use UTC dates and include context compression.')}}</p>
    </details>
    <label class="default"><input v-model="draft.default" type="checkbox">{{tr('默认模型','Default model')}}</label>
    <p v-if="message&&failed" role="alert" class="error">{{message}}</p>
    <div class="actions"><button v-if="draft.id" type="button" class="delete" @click="remove(draft)">{{tr('删除','Delete')}}</button><span class="spacer"/><button type="submit" :disabled="!selectedProtocol||!levels.includes(draft.reasoning)">{{tr('保存','Save')}}</button><button type="button" @click="close">{{tr('取消','Cancel')}}</button></div>
   </fieldset>
  </form></dialog></Teleport>
  <p v-if="message&&!dialog" role="status" :class="failed?'error':'success'">{{message}}</p>
 </section>
</template>

<style scoped>
ul{list-style:none;padding:0}li{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;margin:.6rem 0}li span{flex:1;overflow-wrap:anywhere}fieldset{border:0;padding:0;min-width:0}label{display:block;margin:.6rem 0}.default{display:flex;align-items:center;gap:.5rem}.default input{width:auto}.actions{display:flex;gap:.5rem}.error{color:var(--danger)}.success{color:var(--text)}
.profile-row{display:grid;grid-template-columns:1fr 1fr 1fr;gap:.6rem;width:100%;text-align:left;padding:.8rem}.ai-profile-dialog{margin:auto;border:0;background:var(--surface);color:var(--text);border-radius:.6rem;padding:1.2rem;width:min(560px,calc(100% - 2rem));max-height:90dvh;overflow:auto;box-sizing:border-box}.ai-profile-dialog::backdrop{background:var(--backdrop)}.ai-profile-dialog input,.ai-profile-dialog select{width:100%;box-sizing:border-box}.ai-profile-dialog .default input{width:auto}.spacer{flex:1}.delete{color:var(--danger)}
</style>
