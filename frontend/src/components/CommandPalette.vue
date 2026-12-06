<script setup lang="ts">
import {computed,nextTick,ref,watch} from 'vue'
import UiIcon from './UiIcon.vue'

export type CommandItem={
  id:string
  group:string
  label:string
  hint?:string
  icon?:string
  run:()=>void
}

const props=defineProps<{
  open:boolean
  items:CommandItem[]
  query:string
  label:string
  placeholder:string
  emptyText:string
  searchText:string
  hints?:{select:string;open:string;close:string}
}>()
const emit=defineEmits<{'update:query':[value:string];close:[]}>()

const input=ref<HTMLInputElement>(),active=ref(0)
const filtered=computed(()=>{
  const key=props.query.trim().toLocaleLowerCase()
  const list=key?props.items.filter(item=>`${item.label} ${item.hint||''}`.toLocaleLowerCase().includes(key)):props.items
  return list.slice(0,40)
})
const groups=computed(()=>{
  const result:Array<[string,CommandItem[]]>=[]
  for(const item of filtered.value){
    const found=result.find(([group])=>group===item.group)
    if(found)found[1].push(item)
    else result.push([item.group,[item]])
  }
  return result
})
const flat=computed(()=>groups.value.flatMap(([,items])=>items))
const activeId=computed(()=>flat.value[active.value]?.id||'')
watch(()=>props.open,async open=>{
  if(!open)return
  emit('update:query','')
  active.value=0
  await nextTick()
  input.value?.focus()
})
watch(()=>props.query,()=>{active.value=0})
watch(()=>props.items,()=>{if(active.value>=flat.value.length)active.value=0})
function indexOf(item:CommandItem){return flat.value.indexOf(item)}
function move(delta:number){
  if(!flat.value.length)return
  active.value=(active.value+delta+flat.value.length)%flat.value.length
  void nextTick(()=>document.getElementById(`command-item-${activeId.value}`)?.scrollIntoView({block:'nearest'}))
}
function run(item:CommandItem){emit('close');item.run()}
function onKeydown(event:KeyboardEvent){
  if(event.key==='ArrowDown'){event.preventDefault();move(1)}
  else if(event.key==='ArrowUp'){event.preventDefault();move(-1)}
  else if(event.key==='Enter'){event.preventDefault();const item=flat.value[active.value];if(item)run(item)}
  else if(event.key==='Escape'){event.preventDefault();emit('close')}
  else if(event.key==='Tab'){event.preventDefault()}
}
</script>

<template>
<Teleport to="body">
<section v-if="open" class="command-backdrop" role="presentation" @mousedown.self="emit('close')">
<div class="command" role="dialog" aria-modal="true" :aria-label="label">
<div class="command-input">
<UiIcon name="search"/>
<input ref="input" :value="query" type="text" role="combobox" aria-autocomplete="list" aria-controls="command-list" :aria-expanded="flat.length>0" :aria-activedescendant="activeId?`command-item-${activeId}`:undefined" :placeholder="placeholder" :aria-label="searchText" autocomplete="off" spellcheck="false" @input="emit('update:query',($event.target as HTMLInputElement).value)" @keydown="onKeydown">
<kbd>esc</kbd>
</div>
<ul id="command-list" class="command-list" role="listbox" :aria-label="label">
<template v-for="[group,items] in groups" :key="group">
<li class="command-group" role="presentation">{{group}}</li>
<li v-for="item in items" :id="`command-item-${item.id}`" :key="item.id" class="command-item" :class="{active:indexOf(item)===active}" role="option" :aria-selected="indexOf(item)===active" @mouseenter="active=indexOf(item)" @mousedown.prevent="run(item)">
<UiIcon v-if="item.icon" :name="item.icon"/>
<span class="command-label">{{item.label}}</span>
<span v-if="item.hint" class="command-hint">{{item.hint}}</span>
</li>
</template>
<li v-if="!flat.length" class="command-empty" role="presentation">{{emptyText}}</li>
</ul>
<div class="command-foot" aria-hidden="true"><span><kbd>↑</kbd><kbd>↓</kbd><em>{{hints?.select}}</em></span><span><kbd>↵</kbd><em>{{hints?.open}}</em></span><span><kbd>esc</kbd><em>{{hints?.close}}</em></span></div>
</div>
</section>
</Teleport>
</template>

<style scoped>
.command-backdrop {
  position: fixed; inset: 0; z-index: 200; display: flex; justify-content: center;
  padding: min(14vh, 120px) 16px 16px;
  background: var(--backdrop); backdrop-filter: blur(4px);
  animation: fade-in var(--dur-2) var(--ease);
}
.command {
  width: min(560px, 100%); max-height: 70vh; display: flex; flex-direction: column;
  background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius-xl);
  box-shadow: var(--shadow-3); overflow: hidden;
  animation: rise var(--dur-2) var(--ease);
}
.command-input {
  display: flex; align-items: center; gap: 9px; padding: 0 14px;
  height: 52px; border-bottom: 1px solid var(--border-soft); flex: none;
}
.command-input .ui-icon { width: 16px; height: 16px; color: var(--text-muted); }
.command-input input {
  flex: 1; min-width: 0; border: 0; padding: 0; background: transparent;
  font-size: 15px; color: var(--text);
}
.command-input input:focus { outline: none; box-shadow: none; }
.command-input kbd, .command-foot kbd {
  font: inherit; font-size: 10.5px; padding: 1px 5px; border-radius: 4px;
  border: 1px solid var(--border-strong); color: var(--text-muted); background: var(--surface-2);
}
.command-list { list-style: none; margin: 0; padding: 6px; overflow: auto; flex: 1; min-height: 0; }
.command-group {
  padding: 8px 10px 4px; font-size: 10.5px; font-weight: 700; letter-spacing: 0.07em;
  text-transform: uppercase; color: var(--text-muted);
}
.command-item {
  display: flex; align-items: center; gap: 9px; padding: 8px 10px;
  border-radius: var(--radius-sm); font-size: 13.5px; color: var(--text); cursor: pointer;
}
.command-item .ui-icon { width: 15px; height: 15px; color: var(--text-muted); }
.command-item.active { background: var(--accent-soft); color: var(--accent-ink); }
.command-item.active .ui-icon { color: var(--accent-ink); }
.command-label { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.command-hint {
  flex: none; max-width: 42%; font-size: 11px; color: var(--text-faint);
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
}
.command-item.active .command-hint { color: var(--accent-ink); opacity: 0.75; }
.command-empty { padding: 22px 12px; text-align: center; font-size: 12.5px; color: var(--text-muted); }
.command-foot {
  flex: none; display: flex; gap: 12px; padding: 8px 14px;
  border-top: 1px solid var(--border-soft); color: var(--text-faint);
}
.command-foot span { display: inline-flex; align-items: center; gap: 3px; }
.command-foot em { font-style: normal; margin-left: 4px; font-size: 11px; }
@media (max-width: 700px) {
  .command-backdrop { padding: 8vh 10px 10px; }
  .command { max-height: 80vh; }
}
</style>
