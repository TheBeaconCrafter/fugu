<script setup>
import { ref, computed, watch } from 'vue'
import { listAvatarSrc } from '@/utils/avatar'

// A person's picture: the one the API says to show (`avatar`, the AvatarRef
// of user lists: an uploaded picture, their Gravatar or initials), else their
// Gravatar, otherwise the first letter of their name on a pale tint that
// stays the same for that person.
const props = defineProps({
  name: { type: String, default: '' },
  email: { type: String, default: '' },
  avatar: { type: Object, default: () => undefined },
  size: { type: Number, default: 32 }
})

const failed = ref(false)
const src = computed(() => listAvatarSrc(props.avatar, props.email, props.size))
watch(src, () => { failed.value = false })

const initial = computed(() => ((props.name || props.email || '?').trim()[0] || '?').toUpperCase())

// stable hue per person, spread around the colour wheel
const hue = computed(() => {
  const s = props.name || props.email || ''
  let h = 0
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0
  return (h * 137) % 360
})
</script>

<template>
  <span class="user-avatar" :style="{ '--avatar-size': size + 'px', '--avatar-hue': hue }" aria-hidden="true">
    <span class="user-avatar-initial">{{ initial }}</span>
    <img v-if="src && !failed" :src="src" alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" :width="size" :height="size" @error="failed = true" />
  </span>
</template>
