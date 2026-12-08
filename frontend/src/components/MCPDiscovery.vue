<script setup lang="ts">
import {computed,onBeforeUnmount,onMounted,ref} from 'vue'
import {DialogContent,DialogOverlay,DialogPortal,DialogRoot,DialogTitle} from 'reka-ui'
import {captureAIClient} from '../ai'
import {language} from '../i18n'
import {errorMessage} from '../errors'
import {discoverMCPServices,type MCPRecommendation} from '../mcpDiscovery'
const props=defineProps<{open?:boolean}>()
const emit=defineEmits<{close:[];selected:[value:MCPRecommendation]}>()
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const client=captureAIClient(),controller=new AbortController()
const step=ref(1),description=ref(''),loading=ref(true),busy=ref(false),problem=ref('')
const profile=ref<{id:string;version:number;label:string;model:string}>()
const suggestions=ref<MCPRecommendation[]>([]),selected=ref(-1),expanded=ref(-1)
const canDiscover=computed(()=>!!profile.value&&!!description.value.trim()&&!loading.value&&!busy.value)
async function loadProfiles(){
 loading.value=true;problem.value='';profile.value=undefined
 try{
  const result=await client.request('/ai/profiles',undefined,{signal:controller.signal})
  profile.value=result.Profiles?.find((item:any)=>item.default)||result.Profiles?.[0]
 }catch(error){if(!controller.signal.aborted)problem.value=errorMessage(error)}
 finally{loading.value=false}
}
onMounted(loadProfiles)
onBeforeUnmount(()=>{controller.abort();client.close()})
async function discover(){
 if(!canDiscover.value||!profile.value)return
 busy.value=true;problem.value='';suggestions.value=[];selected.value=-1;expanded.value=-1
 try{
  const values=await discoverMCPServices(client.proxy,description.value,profile.value,language.value,controller.signal,async(queries,signal)=>{const result=await client.request('/admin/mcp/registry/search',{queries},{signal});return result.Registry})
  suggestions.value=values;step.value=2
 }catch(error){if(!controller.signal.aborted)problem.value=errorMessage(error)}
 finally{busy.value=false}
}
function choose(index:number){selected.value=index;expanded.value=index}
function finish(){const item=suggestions.value[selected.value];if(item&&!busy.value)emit('selected',item)}
</script>
<template>
 <DialogRoot :open="props.open??true" @update:open="value=>{if(!value)emit('close')}">
  <DialogPortal>
   <DialogOverlay class="dialog-overlay"/>
   <DialogContent class="discovery dialog-surface" :aria-label="tr('MCP 发现','Discover MCP')">
    <DialogTitle as-child><h2>{{tr('MCP 发现','Discover MCP')}} · {{tr('步骤','Step')}} {{step}} / 2</h2></DialogTitle>
    <div class="discovery-body">
     <template v-if="step===1">
      <label class="description-label" for="mcp-discovery-description">{{tr('需要什么 MCP 功能？','What MCP capabilities do you need?')}}</label>
      <textarea id="mcp-discovery-description" v-model="description" :disabled="busy" maxlength="2000" :placeholder="tr('例如：搜索网页、读取项目文档，或查询我的日历。','For example: search the web, read project documentation, or query my calendar.')"/>
      <p v-if="loading" role="status">{{tr('正在读取 AI 配置…','Loading AI configuration…')}}</p>
      <p v-else-if="profile" class="model">{{tr('使用管理员的 AI 配置：','Administrator AI configuration: ')}}{{profile.label}} · {{profile.model}}</p>
      <p v-else role="status">{{tr('请先在当前管理员的账号中配置 AI 模型，才能使用 MCP 发现。','Configure an AI model in the current administrator account before using MCP discovery.')}} <a href="/member" target="_blank" rel="noopener noreferrer">{{tr('配置 AI','Configure AI')}}</a> <button type="button" @click="loadProfiles">{{tr('重新检查','Check again')}}</button></p>
      <p v-if="busy" role="status" class="discovering"><span class="spinner" aria-hidden="true"/>{{tr('AI 正在推荐 MCP 服务…','AI is recommending MCP services…')}}</p>
     </template>
     <template v-else>
      <p class="hint">{{tr('AI 推荐尚未验证。地址缺失或传输方式不确定的候选会保留，请补齐配置并测试连接。','AI recommendations are unverified. Candidates with missing endpoints or uncertain transports are retained; complete the configuration and test the connection.')}}</p>
      <p v-if="!suggestions.length" role="status">{{tr('没有找到有效的 MCP 配置结果，请调整描述后重试。','No valid MCP configuration results. Refine the description and try again.')}}</p>
      <div role="radiogroup" :aria-label="tr('MCP 服务建议','MCP recommendations')" class="recommendations">
       <article v-for="(item,index) in suggestions" :key="index" :class="{chosen:selected===index}">
        <div class="recommendation-heading">
         <input type="radio" name="mcp-recommendation" :value="index" :checked="selected===index" :aria-label="item.name" @change="choose(index)">
         <button type="button" class="recommendation-title" :aria-expanded="expanded===index" :aria-controls="`mcp-recommendation-${index}`" @click="expanded=expanded===index?-1:index"><strong>{{item.name}}</strong><span>{{expanded===index?'−':'+'}}</span></button>
        </div>
        <div v-if="expanded===index" :id="`mcp-recommendation-${index}`" class="recommendation-detail">
         <p>{{item.description}}</p><p><b>{{tr('推荐理由：','Why: ')}}</b>{{item.reason}}</p>
         <p><b>{{tr('服务地址：','Endpoint: ')}}</b><code>{{item.endpoint||tr('待管理员确认','Administrator confirmation needed')}}</code></p>
         <p>{{tr('类型：','Mode: ')}}{{item.mode==='public'?tr('公共服务','Public service'):tr('个人服务','Personal service')}} · {{tr('认证：','Authentication: ')}}{{item.auth==='none'?tr('无认证','None'):item.auth==='header'?`API Key Header (${item.header})`:'Bearer Token'}}</p>
         <p v-if="item.setup" class="setup">{{item.setup}}</p><p v-if="item.credentialHelp">{{item.credentialHelp}}</p>
         <a v-if="item.documentationUrl" :href="item.documentationUrl" target="_blank" rel="noopener noreferrer">{{tr('服务文档','Service documentation')}}</a>
        </div>
       </article>
      </div>
     </template>
     <p v-if="problem" role="alert" class="error">{{problem}}</p>
    </div>
    <footer><button v-if="step===2" type="button" @click="step=1;problem=''">{{tr('上一步','Back')}}</button><span/>
     <button type="button" @click="emit('close')">{{tr('取消','Cancel')}}</button>
     <button v-if="step===1" type="button" class="primary" :disabled="!canDiscover" @click="discover">{{tr(busy?'正在推荐…':'下一步',busy?'Recommending…':'Next')}}</button>
     <button v-else type="button" class="primary" :disabled="selected<0" @click="finish">{{tr('完成','Finish')}}</button>
    </footer>
   </DialogContent>
  </DialogPortal>
 </DialogRoot>
</template>
<style scoped>
.discovery{width:min(720px,calc(100vw - 32px));max-height:88dvh;display:flex;flex-direction:column;padding:0;overflow:hidden;background:var(--surface);border:1px solid var(--border);border-radius:var(--radius-xl);box-shadow:var(--shadow-3)}
h2{margin:0;padding:18px 24px;font-size:16px;border-bottom:1px solid var(--border-soft)}
.discovery-body{padding:18px 24px;min-height:0;overflow:auto;font-size:13px}
.description-label{display:block;margin-bottom:8px}
textarea{width:100%;min-height:130px;resize:vertical}
.model,.hint{color:var(--text-muted);font-size:12px;line-height:1.6}
.discovering{display:flex;align-items:center;gap:8px}
.spinner{width:14px;height:14px;border:2px solid var(--border);border-top-color:var(--accent);border-radius:50%;animation:spin .8s linear infinite}
@keyframes spin{to{transform:rotate(360deg)}}
.recommendations{display:grid;gap:8px}
article{border:1px solid var(--border);border-radius:var(--radius-md);overflow:hidden}
article.chosen{border-color:var(--accent)}
.recommendation-heading{display:flex;align-items:center;gap:10px;padding:10px 12px;background:var(--surface-2)}
.recommendation-heading input{width:auto;margin:0;flex:none}
.recommendation-title{display:flex;align-items:center;justify-content:space-between;flex:1;min-width:0;padding:0;border:0;background:none;text-align:left;color:var(--text);font:inherit}
.recommendation-title strong{overflow-wrap:anywhere}
.recommendation-detail{padding:0 16px 14px;overflow-wrap:anywhere}
.recommendation-detail p{line-height:1.6}
.recommendation-detail .setup{white-space:pre-wrap}
footer{display:flex;align-items:center;gap:8px;padding:12px 24px;border-top:1px solid var(--border);background:var(--surface-2)}
footer span{flex:1}
</style>
