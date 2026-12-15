<script setup>
import { ref, computed, inject, watch } from 'vue'
import { avatarHue, gravatarUrl, initialsFor } from '@/utils/avatar'

// The signed in user's picture: the uploaded one, else their Gravatar
// ("auto"), else initials on a pale tint of their own hue. Pass `src`/`source`
// to preview a picture that is not saved yet.
const props = defineProps({
  user: { type: Object, default: () => undefined },
  size: { type: Number, default: 28 },
  // overrides for previews on the profile page
  source: { type: String, default: () => undefined },
  src: { type: String, default: () => undefined }
})

const preferences = inject('preferences', null)
const gravatarFailed = ref(false)

const prefs = computed(() => preferences ? preferences.state : {})
const name = computed(() => prefs.value.displayName || (props.user && props.user.username) || '')
const email = computed(() => (props.user && props.user.email) || '')
const source = computed(() => props.source || prefs.value.avatarSource || 'auto')
const uploaded = computed(() => props.src !== undefined ? props.src : prefs.value.avatar)

watch(email, () => { gravatarFailed.value = false })

const image = computed(() => {
  if (source.value === 'upload' && uploaded.value) return uploaded.value
  if (source.value === 'auto' && email.value && !gravatarFailed.value) {
    return gravatarUrl(email.value, Math.min(256, Math.round(props.size * 2)))
  }
  return ''
})

const style = computed(() => ({
  '--avatar-size': props.size + 'px',
  '--avatar-hue': avatarHue((props.user && props.user.username) || email.value)
}))
</script>

<template>
  <span class="user-avatar" :style="style" aria-hidden="true">
    <span class="user-avatar-initial" v-text="initialsFor(name)" />
    <img v-if="image" :src="image" alt="" referrerpolicy="no-referrer" @error="gravatarFailed = true" />
  </span>
</template>
