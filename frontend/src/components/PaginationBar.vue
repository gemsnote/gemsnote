<script setup lang="ts">
import { computed } from 'vue'
import UiIcon from './UiIcon.vue'
import { t } from '../i18n'

// Shared pager for the admin tables. The caller owns the data window; this
// only renders the summary + prev/next controls so every list looks the same.
const props = defineProps<{
  page: number
  label: string
  pageCount?: number
  total?: number
  hasNext?: boolean
  pageSize?: number
}>()
const emit = defineEmits<{ 'update:page': [value: number] }>()

const canPrev = computed(() => props.page > 1)
const canNext = computed(() => props.pageCount != null ? props.page < props.pageCount : !!props.hasNext)
const summary = computed(() => {
  if (props.total != null && props.pageCount != null) {
    return t('共 {total} 项 · 第 {page} / {pages} 页', { total: props.total, page: props.page, pages: props.pageCount })
  }
  return t('第 {page} 页 · 每页 {size} 条', { page: props.page, size: props.pageSize ?? 20 })
})
function go(delta: number) {
  const next = props.page + delta
  if (next < 1) return
  if (props.pageCount != null && next > props.pageCount) return
  emit('update:page', next)
}
</script>

<template>
<nav class="pager" :aria-label="label">
  <button type="button" :disabled="!canPrev" @click="go(-1)"><UiIcon name="chevron-left"/>{{ t('上一页') }}</button>
  <span class="pager-summary" role="status" aria-live="polite">{{ summary }}</span>
  <button type="button" :disabled="!canNext" @click="go(1)">{{ t('下一页') }}<UiIcon name="chevron-right"/></button>
</nav>
</template>
