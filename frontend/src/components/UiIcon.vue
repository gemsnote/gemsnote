<script setup lang="ts">
import {computed} from 'vue'
const props=defineProps<{name:string;filled?:boolean}>()
// Single stroked 24x24 icon set. Keep paths on the 1.5px grid so mixed sizes
// stay optically consistent; glyph characters are no longer used as icons.
const paths:Record<string,string>={
  // navigation / chrome
  plus:'M12 5v14 M5 12h14',
  minus:'M5 12h14',
  close:'M6 6l12 12 M18 6L6 18',
  stop:'M6 6h12v12H6z',
  check:'M4.5 12.5l5 5L20 6.5',
  'chevron-left':'M15 6l-6 6 6 6',
  'chevron-right':'M9 6l6 6-6 6',
  'arrow-down':'M12 4v16 M5 13l7 7 7-7',
  'chevron-down':'M6 9l6 6 6-6',
  'chevron-up':'M6 15l6-6 6 6',
  more:'M5 12h.01 M12 12h.01 M19 12h.01',
  sort:'M7 4v16 M4 17l3 3 3-3 M17 20V4 M14 7l3-3 3 3',
  menu:'M4 7h16 M4 12h16 M4 17h16',
  search:'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14 M16.2 16.2L21 21',
  // content actions
  edit:'M12 20h9 M16 4l4 4-11 11-4 1 1-4L17 5a2.1 2.1 0 0 1 3 3',
  preview:'M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6-10-6-10-6 M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6',
  image:'M3 3h18v18H3z M8.5 9a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3 M3 17l5-5 4 4 3-3 6 6',
  attachment:'M8 12.5l5-5a3 3 0 0 1 4 4l-7 7a5 5 0 0 1-7-7l8-8a7 7 0 0 1 10 10l-7 7',
  move:'M4 7h15m-4-4 4 4-4 4 M20 17H5m4-4-4 4 4 4',
  copy:'M9 8h12v13H9z M15 8V3H3v13h6',
  share:'M18 8a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5 M6 14.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5 M18 21a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5 M8.2 11l7.6-4.2 M8.2 13l7.6 4.2',
  history:'M3 12a9 9 0 1 0 2-5 M3 3v5h5 M12 7v5l3 2',
  export:'M12 3v12m-4-4 4 4 4-4 M4 17v4h16v-4',
  restore:'M3 7v5h5 M4 12a8 8 0 1 1 2 6 M12 8v4l3 2',
  delete:'M4 7h16 M9 7V4h6v3 M6 7l1 14h10l1-14 M10 11v6 M14 11v6',
  refresh:'M20 11a8 8 0 1 0-2.3 5.7 M20 4v7h-7',
  star:'M12 3.6l2.6 5.3 5.9.9-4.3 4.1 1 5.8-5.2-2.7-5.2 2.7 1-5.8L3.5 9.8l5.9-.9z',
  lock:'M5 11h14v10H5z M8 11V7a4 4 0 0 1 8 0v4',
  unlock:'M5 11h14v10H5z M8 11V7a4 4 0 0 1 8 0',
  warning:'M12 3.6L21.5 20h-19z M12 9v5 M12 16.8v.2',
  markdown:'M4 6v12 M4 6l3.5 6L11 6v12 M17 10v8 M13 14h8',
  folder:'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  'file-text':'M6 3h8l4 4v14H6z M14 3v5h4 M9 12h6 M9 16h6',
  tag:'M4 10.5V5h5.5l9 9-5.5 5.5z M7.5 8a.5.5 0 1 0 0-1 .5.5 0 0 0 0 1',
  user:'M12 4.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7 M4.5 20a7.5 7.5 0 0 1 15 0',
  settings:'M12 9.2a2.8 2.8 0 1 0 0 5.6 2.8 2.8 0 0 0 0-5.6 M19 12a7 7 0 0 0-.1-1.2l2-1.5-2-3.4-2.3.9a7 7 0 0 0-2-1.2L14.2 3h-4l-.4 2.6a7 7 0 0 0-2 1.2l-2.3-.9-2 3.4 2 1.5a7 7 0 0 0 0 2.4l-2 1.5 2 3.4 2.3-.9a7 7 0 0 0 2 1.2l.4 2.6h4l.4-2.6a7 7 0 0 0 2-1.2l2.3.9 2-3.4-2-1.5c.06-.4.1-.8.1-1.2z',
  'panel-left':'M3 5h18v14H3z M9 5v14',
  'panel-left-close':'M3 5h18v14H3z M9 5v14 M7 10l-2 2 2 2',
  sparkles:'M12 4l1.6 4.4L18 10l-4.4 1.6L12 16l-1.6-4.4L6 10l4.4-1.6z M18.3 15.4l.8 2 2 .8-2 .8-.8 2-.8-2-2-.8 2-.8z',
}
const d=computed(()=>paths[props.name]||'')
</script>
<template><svg class="ui-icon" viewBox="0 0 24 24" :fill="filled?'currentColor':'none'" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path :d="d"/></svg></template>
