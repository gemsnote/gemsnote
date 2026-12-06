<script setup lang="ts">
import {ref, shallowRef, watch, nextTick, onMounted, onBeforeUnmount} from 'vue'
import {MermaidRenderer, previewDocument} from '../mermaidPreview'
import {signImageRefs} from '../signedImages'
import MermaidDiagram from './MermaidDiagram.vue'
import {protectNoteMedia} from '../noteMediaPolicy'
import {language} from '../i18n'
const props = defineProps<{content: string; markdown: boolean; blockExternalMedia?:boolean}>()
const allowed=ref(false),blocked=ref(0),origins=ref<string[]>([])
const tr=(zh:string,en:string)=>language.value==='en-US'?en:zh
const root = ref<HTMLElement>(), host = ref<HTMLElement>(), html = ref('')
const renderer = shallowRef<MermaidRenderer>()
const targets = shallowRef<{id: string; source: string; element: HTMLElement}[]>([])
let generation = 0
async function update() {
  const id = ++generation
  targets.value = []
  // Release old frames and pending work before replacing document content.
  renderer.value?.dispose()
  renderer.value = undefined
  const parsed = previewDocument(props.content, props.markdown, `mermaid-${Math.random().toString(36).slice(2)}`)
  const protectedBody=props.blockExternalMedia?protectNoteMedia(parsed.html,allowed.value):{html:parsed.html,blocked:0,origins:[]}
  blocked.value=protectedBody.blocked
  origins.value=protectedBody.origins
  const signed = await signImageRefs(protectedBody.html)
  if (generation !== id) return
  html.value = signed
  await nextTick()
  if (generation !== id || !root.value || !host.value) return
  if (parsed.diagrams.length) {
    renderer.value = new MermaidRenderer(host.value)
    targets.value = parsed.diagrams.map(d => ({...d, element: root.value!.querySelector<HTMLElement>(`#${d.id}`)!})).filter(d => d.element)
  }
}
onMounted(update)
watch(() => [props.content, props.markdown,props.blockExternalMedia], ()=>{allowed.value=false;void update()})
onBeforeUnmount(() => { generation++; renderer.value?.dispose() })
</script>
<template>
<div class="rendered">
 <div v-if="blockExternalMedia&&!allowed&&blocked" class="media-policy" role="status"><small>{{tr('已阻止外部图片自动加载。图片地址可能包含笔记信息；加载会将地址和网络信息发送给外站。','External images are blocked. Their addresses may contain note information; loading sends those addresses and network information to other sites.')}}</small><small>{{origins.join(' · ')}}</small><button @click="allowed=true;update()">{{tr('加载外部图片','Load external images')}}</button></div>
 <div ref="root" v-html="html"></div>
 <div ref="host"></div>
 <template v-if="renderer"><Teleport v-for="target in targets" :key="target.id" :to="target.element"><MermaidDiagram :source="target.source" :renderer="renderer"/></Teleport></template>
</div>
</template>
<style scoped>.media-policy{padding:.5rem;background:var(--surface-3);border:1px solid var(--border-strong);font-size:.85rem}.media-policy small{display:block}.rendered :deep(img[data-blocked-media]){min-width:2rem;min-height:1rem;background:var(--surface-3)}</style>
