<script setup lang="ts">
import {computed,onMounted,onBeforeUnmount,ref,watch} from 'vue'
import {type Params} from '../api'
import {captureAIClient} from '../ai'
import {language} from '../i18n'
import {errorMessage} from '../errors'
import {confirmAction} from '../dialogs'

type ModelCapability={id:string;reasoningLevels:string[];source:string}
type Protocol={id:string;label:string;defaultBaseUrl:string;reasoningLevels:string[];models?:ModelCapability[]}
type Profile={id:string;label:string;apiStyle:string;model:string;baseUrl:string;reasoning:string;contextLimit:number;default:boolean;version:number;hasKey:boolean}
const client=captureAIClient(),request=client.request
onBeforeUnmount(()=>{client.close();apiKey.value=''})
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const protocols=ref<Protocol[]>([])
const profiles=ref<Profile[]>([]), busy=ref(false), message=ref(''), failed=ref(false), apiKey=ref('')
const fresh=():Profile=>({id:'',label:'',apiStyle:protocols.value[0]?.id||'',model:'',baseUrl:protocols.value[0]?.defaultBaseUrl||'',reasoning:protocols.value[0]?.reasoningLevels[0]||'default',contextLimit:32768,default:false,version:0,hasKey:false})
const draft=ref(fresh())
async function load(){profiles.value=(await request('/ai/profiles')).Profiles}
onMounted(()=>perform(async()=>{const caps=await request('/ai/capabilities');protocols.value=caps.AI.Protocols;await load();reset()}))
const selectedProtocol=computed(()=>protocols.value.find(p=>p.id===draft.value.apiStyle))
const levels=computed(()=>selectedProtocol.value?.models?.find(m=>m.id===draft.value.model)?.reasoningLevels||selectedProtocol.value?.reasoningLevels||[])
watch([()=>draft.value.apiStyle,()=>draft.value.model],()=>{if(!levels.value.includes(draft.value.reasoning))draft.value.reasoning=levels.value[0]||''})
const levelLabel=(level:string)=>(({default:tr('模型默认','Model default'),off:tr('关闭','Off'),none:tr('关闭','Off'),low:tr('低','Low'),medium:tr('中','Medium'),high:tr('高','High'),xhigh:tr('极高','Extra high'),max:tr('最高','Maximum')} as Record<string,string>)[level]||level)
function changeProtocol(){const selected=selectedProtocol.value;if(!selected)return;if(!draft.value.baseUrl||protocols.value.some(p=>p.defaultBaseUrl===draft.value.baseUrl))draft.value.baseUrl=selected.defaultBaseUrl;draft.value.reasoning=selected.reasoningLevels[0]||'off'}
function edit(p:Profile){draft.value={...p};apiKey.value='';message.value=''}
function reset(){draft.value=fresh();apiKey.value=''}
async function perform(action:()=>Promise<void>){if(busy.value)return;busy.value=true;message.value='';failed.value=false;try{await action()}catch(e){message.value=errorMessage(e);failed.value=true}finally{busy.value=false}}
async function save(){await perform(async()=>{
 const p=draft.value, payload:Params={...p};if(apiKey.value)payload.apiKey=apiKey.value
 await request(p.id?`/ai/profiles/${p.id}`:'/ai/profiles',payload,{method:p.id?'PATCH':'POST'})
 apiKey.value='';await load();reset();message.value=tr('模型配置已保存','Model configuration saved')
})}
async function remove(p:Profile){if(!await confirmAction(tr('删除此模型配置及其密钥？','Delete this model configuration and its key?')))return;await perform(async()=>{await request(`/ai/profiles/${p.id}`,{version:p.version},{method:'DELETE'});await load();if(draft.value.id===p.id)reset()})}
async function test(p:Profile){if(!await confirmAction(tr('测试连接会向模型供应商发送少量请求，可能产生费用。继续？','Testing sends a small request to the provider and may incur charges. Continue?')))return;await perform(async()=>{await request(`/ai/profiles/${p.id}/test`,{version:p.version});message.value=tr('连接测试成功','Connection test successful')})}
</script>

<template>
 <section class="ai-profiles">
  <h2>{{tr('AI 模型配置','AI model configurations')}}</h2>
  <p class="muted">{{tr('密钥加密保存在服务端，不会下发到客户端。模型地址需由部署管理员允许。','Keys are encrypted on the server and never sent to clients. Endpoints must be allowed by the deployment administrator.')}}</p>
  <ul><li v-for="p in profiles" :key="p.id"><span>{{p.label}} · {{p.model}}{{p.default?' ★':''}}</span><button :disabled="busy" @click="edit(p)">{{tr('编辑','Edit')}}</button><button :disabled="busy" @click="test(p)">{{tr('测试连接','Test connection')}}</button><button :disabled="busy" @click="remove(p)">{{tr('删除','Delete')}}</button></li></ul>
  <form @submit.prevent="save">
   <fieldset :disabled="busy||!protocols.length">
    <legend>{{draft.id?tr('编辑模型','Edit model'):tr('新增模型','Add model')}}</legend>
    <label>{{tr('名称','Name')}}<input v-model="draft.label" required maxlength="100"></label>
    <label>{{tr('API 协议','API protocol')}}<select v-model="draft.apiStyle" @change="changeProtocol"><option v-for="p in protocols" :key="p.id" :value="p.id">{{p.label}}</option></select></label>
    <label>{{tr('思考模式','Reasoning mode')}}<select v-model="draft.reasoning"><option v-for="level in levels" :key="level" :value="level">{{levelLabel(level)}}</option></select></label>
    <label>{{tr('模型 ID','Model ID')}}<input v-model="draft.model" list="ai-profile-model-candidates" required maxlength="200" autocomplete="off"><datalist id="ai-profile-model-candidates"><option v-for="m in selectedProtocol?.models||[]" :key="m.id" :value="m.id" /></datalist></label>
    <p class="muted">{{tr('候选模型来自已核对的文档，不代表当前密钥可用。未列出的模型只提供协议默认模式；模型默认可能仍会推理。','Candidates come from checked documentation, not your key’s access. Unlisted models use protocol defaults; model defaults may still reason.')}}</p>
    <label>{{tr('API 地址（含版本路径）','API base URL (including version path)')}}<input v-model="draft.baseUrl" type="url" required></label>
    <label>{{draft.hasKey?tr('替换密钥（留空保留）','Replacement key (leave blank to keep)'):tr('API 密钥','API key')}}<input v-model="apiKey" type="password" :required="!draft.hasKey" autocomplete="new-password" maxlength="16384"></label>
    <label>{{tr('上下文上限','Context limit')}}<input v-model.number="draft.contextLimit" type="number" min="1024" max="2000000" required></label>
    <label class="default"><input v-model="draft.default" type="checkbox">{{tr('默认模型','Default model')}}</label>
    <div class="actions"><button type="submit" :disabled="!selectedProtocol||!levels.includes(draft.reasoning)">{{tr('保存配置','Save configuration')}}</button><button type="button" @click="reset">{{tr('取消','Cancel')}}</button></div>
   </fieldset>
  </form>
  <p v-if="message" role="status" :class="failed?'error':'success'">{{message}}</p>
 </section>
</template>

<style scoped>
ul{list-style:none;padding:0}li{display:flex;align-items:center;gap:.5rem;flex-wrap:wrap;margin:.6rem 0}li span{flex:1;overflow-wrap:anywhere}fieldset{border:0;padding:0;min-width:0}label{display:block;margin:.6rem 0}.default{display:flex;align-items:center;gap:.5rem}.default input{width:auto}.actions{display:flex;gap:.5rem}.error{color:#b42318}.success{color:#193b35}
</style>
