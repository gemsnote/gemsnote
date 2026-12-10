<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { activeDialog, closeDialog } from '../dialogs'
import { t } from '../i18n'
import {DialogRoot,DialogPortal,DialogOverlay,DialogContent,DialogTitle} from 'reka-ui'

const dialog=ref<HTMLDialogElement>(),input=ref<HTMLInputElement>(),value=ref('')
watch(activeDialog, async request=>{
  dialog.value?.close()
  if(!request)return
  value.value=request.initialValue
  await nextTick()
  if(request.kind==='shared-copy')return
  dialog.value?.showModal()
  input.value?.focus()
  input.value?.select()
})
</script>

<template>
  <dialog ref="dialog" class="choice-dialog app-dialog" :aria-label="t('珠玑笔记')" @cancel.prevent="closeDialog(false)">
    <form v-if="activeDialog&&activeDialog.kind!=='shared-copy'" @submit.prevent="closeDialog(true,value)">
      <h2>{{t('珠玑笔记')}}</h2>
      <label v-if="activeDialog.kind==='prompt'">{{activeDialog.message}}<input ref="input" v-model="value"></label>
      <p v-else>{{activeDialog.message}}</p>
      <label v-if="activeDialog.kind==='checkbox'" class="delete-notes-option"><input v-model="value" type="checkbox" true-value="true" false-value="">{{t('同时删除笔记本里的所有笔记（移入回收站）')}}</label>
      <div class="choice-dialog-actions">
        <button v-if="activeDialog.kind!=='alert'" type="button" autofocus @click="closeDialog(false)">{{t('取消')}}</button>
        <button class="primary" type="submit">{{t('确定')}}</button>
      </div>
    </form>
  </dialog>
  <DialogRoot :open="activeDialog?.kind==='shared-copy'" @update:open="open=>{if(!open)closeDialog(false)}">
    <DialogPortal><DialogOverlay class="dialog-overlay copy-confirm-overlay"/><DialogContent class="choice-dialog dialog-surface copy-confirm-dialog" :aria-describedby="undefined">
      <DialogTitle>{{t('珠玑笔记')}}</DialogTitle>
      <form v-if="activeDialog?.kind==='shared-copy'" @submit.prevent="closeDialog(true,value)">
        <p>{{activeDialog.message}}</p>
        <label>{{t('选择要更新的旧副本')}}<select v-model="value"><option v-for="item in activeDialog.choices" :key="item.id" :value="item.id">{{item.title}} · {{item.id.slice(-6)}}</option></select></label>
        <p class="muted">{{t('更新会覆盖旧副本的标题、正文、标签、格式和附件。笔记本中本地新增的内容会保留。')}}</p>
        <div class="choice-dialog-actions"><button type="button" @click="closeDialog(false)">{{t('取消')}}</button><button type="button" @click="closeDialog(true,'new')">{{t('复制新副本')}}</button><button class="primary" type="submit" :disabled="!value">{{t('更新旧副本')}}</button></div>
      </form>
    </DialogContent></DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.app-dialog{border:0;margin:auto;max-height:90vh;overflow:auto}
.app-dialog::backdrop{background:var(--backdrop)}
.copy-confirm-overlay{z-index:200}
.copy-confirm-dialog{z-index:201;max-height:90dvh;overflow:auto}
.delete-notes-option{display:flex;align-items:center;gap:8px}.delete-notes-option input{width:auto}
</style>
