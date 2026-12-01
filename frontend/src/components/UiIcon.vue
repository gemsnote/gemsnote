<script setup lang="ts">
import {computed} from 'vue'
const props=defineProps<{name:string}>()
const paths:Record<string,string>={
  edit:'M12 20h9 M16 4l4 4-11 11-4 1 1-4L17 5a2.1 2.1 0 0 1 3 3',
  preview:'M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6 M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6',
  image:'M3 3h18v18H3z M8.5 9a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3 M3 17l5-5 4 4 3-3 6 6',
  attachment:'M8 12.5l5-5a3 3 0 0 1 4 4l-7 7a5 5 0 0 1-7-7l8-8a7 7 0 0 1 10 10l-7 7',
  move:'M4 7h15m-4-4 4 4-4 4 M20 17H5m4-4-4 4 4 4',
  share:'M18 8a2 2 0 1 0 0-4 2 2 0 0 0 0 4 M6 14a2 2 0 1 0 0-4 2 2 0 0 0 0 4 M18 20a2 2 0 1 0 0-4 2 2 0 0 0 0 4 M8 11l8-4 M8 13l8 4',
  history:'M3 12a9 9 0 1 0 2-5 M3 3v5h5 M12 7v5l3 2',
  export:'M12 3v12m-4-4 4 4 4-4 M4 17v4h16v-4',
  restore:'M3 7v5h5 M4 12a8 8 0 1 1 2 6',
  delete:'M4 7h16 M9 7V4h6v3 M6 7l1 14h10l1-14 M10 11v6 M14 11v6',
  lock:'M5 11h14v10H5z M8 11V7a4 4 0 0 1 8 0v4',
  unlock:'M5 11h14v10H5z M8 11V7a4 4 0 0 1 8 0',
}
const d=computed(()=>paths[props.name]||'')
</script>
<template><svg class="ui-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path :d="d"/></svg></template>
