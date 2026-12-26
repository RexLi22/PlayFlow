<script setup lang="ts">
import { ref, watch } from 'vue'
import { media, type User } from './model'
import { users } from './state'
const props = defineProps<{ person: User }>()
const bad = ref(false)
watch(
  () => [props.person.id, users[props.person.id]?.avatar_url, props.person.avatar_url],
  () => (bad.value = false),
)
</script>
<template>
  <img
    v-if="!bad && media(users[person.id]?.avatar_url || person.avatar_url)"
    class="avatar"
    :src="media(users[person.id]?.avatar_url || person.avatar_url)"
    alt=""
    referrerpolicy="no-referrer"
    @error="bad = true"
  />
  <span v-else class="avatar initials" :style="{ '--hue': (person.id * 79 + 190) % 360 }">{{
    Array.from(person.username || '玩')[0]
  }}</span>
</template>
