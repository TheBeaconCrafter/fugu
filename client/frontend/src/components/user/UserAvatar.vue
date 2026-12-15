<script setup>
import { ref, computed, watch } from 'vue'
import md5 from 'js-md5'

// A person's picture: their Gravatar when they have one, otherwise the first
// letter of their name on a pale tint that stays the same for that person.
const props = defineProps({
  name: { type: String, default: '' },
  email: { type: String, default: '' },
  size: { type: Number, default: 32 }
})

const failed = ref(false)
watch(() => props.email, () => { failed.value = false })

const src = computed(() => {
  const mail = (props.email || '').trim().toLowerCase()
  if (!mail) return null
  return 'https://www.gravatar.com/avatar/' + md5(mail) + '?d=404&s=' + (props.size * 2)
})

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
    <img v-if="src && !failed" :src="src" alt="" loading="lazy" :width="size" :height="size" @error="failed = true" />
  </span>
</template>
