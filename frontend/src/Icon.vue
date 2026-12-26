<script setup lang="ts">
defineProps<{ name: string }>()
const paths: Record<string, string> = {
  upload: '<path d="M12 15V3m-5 5 5-5 5 5M3 14v4a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-4"/>',
  mail: '<rect x="2.4" y="4.5" width="19.2" height="15" rx="3.5"/><path d="m3.5 6.5 7 5.3a2.5 2.5 0 0 0 3 0l7-5.3"/>',
  bell: '<path d="M5.4 9a6.6 6.6 0 0 1 13.2 0c0 5.8 2.5 5.2 2.5 7.5 0 .9-.8 1.5-2 1.5H4.9c-1.2 0-2-.6-2-1.5 0-2.3 2.5-1.7 2.5-7.5M10 21a3 3 0 0 0 4 0"/>',
  home: '<path d="M3 10q0-1.5 1.5-2.7l6-4.6q1.5-1.1 3 0l6 4.6Q21 8.5 21 10v8q0 3-3 3H6q-3 0-3-3Z"/><path d="M9 16h6"/>',
  hot: '<path d="M4 14c0-4 2-6 4-8-.1 2 .3 3 1.6 4C12 8 13 5 12 2c5 2 8 7.6 8 12a8 8 0 0 1-16 0Z"/><path d="M9 19c-.5-2.2 1-4 3-6 2 2 3.5 3.8 3 6"/>',
  latest: '<circle cx="12" cy="12" r="9.3"/><path d="M12 6.7V12l3.4 2.1"/>',
  users:
    '<circle cx="9" cy="8" r="4"/><path d="M2 20v-1a7 5 0 0 1 14 0v1m0-16a4 4 0 0 1 0 8m2 2a6 5 0 0 1 4 5v1"/>',
  love: '<path d="M12 21 3.7 13C-2 7.2 6 .1 11.2 5.3l.8.9.8-.9C18 .1 26 7.2 20.3 13Z"/>',
  recent: '<path d="M3 10a9 9 0 1 1 1 7M3 5v5h5M12 7v5l3.5 2"/>',
  game: '<path d="M7.8 5.3c-3.2 0-4.5 3.3-5.5 8.2C1 20 4 21 7.4 17l1-1.2h7.2l1 1.2c3.4 4 6.4 3 5.1-3.5-1-4.9-2.3-8.2-5.5-8.2-3.2 0-3.1.6-4.2.6s-1-.6-4.2-.6Z"/><path d="M6 10.6h4m-2-2v4m7-1h.1m2.2-2h.1"/>',
  playpad:
    '<path fill="currentColor" stroke="none" d="M7 4.7C3.8 4.7 2 8 1 14.5.1 20.2 3 21.7 6.3 18.6L8 16.7h8l1.7 1.9c3.3 3.1 6.2 1.6 5.3-4.1C22 8 20.2 4.7 17 4.7c-1.9 0-3 .7-5 .7s-3.1-.7-5-.7Z"/><path stroke="var(--accent)" stroke-width="1.8" d="M5.2 11h4.6M7.5 8.7v4.6m7.2-1.2h.2m2.5-2.4h.2"/>',
  heart:
    '<path fill="currentColor" stroke="none" d="M12 21.7C9.9 20 .9 13.8.9 8.1A5.9 5.9 0 0 1 12 5.3 5.9 5.9 0 0 1 23.1 8C23.1 13.8 14.1 20 12 21.7Z"/>',
  chat: '<path fill="currentColor" fill-rule="evenodd" stroke="none" d="M12 2C5.7 2 1 6.2 1 11.7s4.7 9.8 11 9.8c1.6 0 3.2-.3 4.6-.8l5.2.9-1.3-4C22 16 23 14 23 11.7 23 6.2 18.3 2 12 2ZM6 11.8a1.35 1.35 0 1 0 2.7 0 1.35 1.35 0 1 0-2.7 0Zm4.65 0a1.35 1.35 0 1 0 2.7 0 1.35 1.35 0 1 0-2.7 0Zm4.65 0a1.35 1.35 0 1 0 2.7 0 1.35 1.35 0 1 0-2.7 0Z"/>',
  share:
    '<path fill="currentColor" stroke="none" d="M13.5 3.1c0-.9 1-1.4 1.7-.7l7.4 7.1a1.6 1.6 0 0 1 0 2.3l-7.4 7c-.7.7-1.7.2-1.7-.7v-3.4C7 14.5 4 17 2 20.3c-.4.7-1.2.5-1.1-.6.7-8.5 4.8-12.8 12.6-13.3Z"/>',
  play: '<path d="M6 4.5q0-1.8 1.6-.9l12.2 7.5q1.5.9 0 1.8L7.6 20.4q-1.6.9-1.6-.9Z" fill="currentColor" stroke="none"/>',
  menu: '<path d="M3 5.5h18M3 12h18M3 18.5h18"/>',
  expand: '<path d="M9 4H4v5m11-5h5v5M4 15v5h5m6 0h5v-5"/>',
  shrink: '<path d="M4 9h5V4m0 16v-5H4M15 4v5h5m0 6h-5v5"/>',
  plus: '<path d="M5 12h14M12 5v14"/>',
  right: '<path d="m9 6 6 6-6 6"/>',
  up: '<path d="m6 15 6-6 6 6"/>',
  down: '<path d="m6 9 6 6 6-6"/>',
  close: '<path d="m6 6 12 12M6 18 18 6"/>',
  pause: '<path stroke-width="4" d="M8 5v14m8-14v14"/>',
}
</script>
<template><svg viewBox="0 0 24 24" aria-hidden="true" v-html="paths[name]"></svg></template>
