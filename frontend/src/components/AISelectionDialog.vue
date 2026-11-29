<script setup lang="ts">
import {ref} from 'vue'
import {aiSourceRange,type AISelection} from '../ai'
import {language} from '../i18n'
const props=defineProps<{content:string;usn:number;contentDigest:string;markdown:boolean}>()
const emit=defineEmits<{done:[value:AISelection|undefined]}>()
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const mode=ref<'reference'|'replace'>('reference'),range=ref<{start:number;end:number}>()
function selected(event:Event){const field=event.target as HTMLTextAreaElement;try{range.value=aiSourceRange(props.content,field.selectionStart,field.selectionEnd)}catch{range.value=undefined}}
</script>
<template>
 <div class="ai-selection-backdrop" @click.self="emit('done',undefined)"><section role="dialog" aria-modal="true" :aria-label="tr('选择正文片段','Select a source passage')">
  <h3>{{tr('选择正文片段','Select a source passage')}}</h3><p>{{tr('在下面选择要发送的原始正文，最多 8000 个字符。未选中的正文不会发送。','Select up to 8,000 characters of source text below. Unselected content is not sent.')}}</p>
  <small v-if="!markdown">{{tr('富文本以 HTML 源文本选择，仅用作参考。','For rich text, select HTML source as read-only reference.')}}</small>
  <textarea readonly :value="content" :aria-label="tr('选区原文','Selection source')" @select="selected" @keyup="selected" @mouseup="selected"/>
  <label><input v-model="mode" type="radio" value="reference">{{tr('仅作为参考，不修改正文','Reference only; keep content unchanged')}}</label>
  <label v-if="markdown"><input v-model="mode" type="radio" value="replace">{{tr('允许提出替换此片段的提案','Allow a proposal to replace this passage')}}</label>
  <small>{{range?tr(`已选择 ${range.end-range.start} 个字符`,`Selected ${range.end-range.start} characters`):tr('请选择有效片段。','Select a valid passage.')}}</small>
  <footer><button @click="emit('done',undefined)">{{tr('取消','Cancel')}}</button><button :disabled="!range" @click="range&&emit('done',{...range,usn,contentDigest,mode})">{{tr('使用此片段','Use this passage')}}</button></footer>
 </section></div>
</template>
<style scoped>
.ai-selection-backdrop{position:fixed;inset:0;background:#0006;z-index:1000;display:grid;place-items:center}.ai-selection-backdrop section{background:white;padding:1rem;width:min(700px,92vw);max-height:90dvh;overflow:auto;border-radius:.6rem}.ai-selection-backdrop textarea{display:block;width:100%;height:35vh;box-sizing:border-box;font-family:monospace;resize:vertical}.ai-selection-backdrop label{display:flex;gap:.4rem;margin:.6rem 0}.ai-selection-backdrop small{display:block}.ai-selection-backdrop footer{display:flex;justify-content:flex-end;gap:.5rem;margin-top:1rem}
</style>
