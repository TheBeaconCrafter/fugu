<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { userStatus } from '@/utils/users'
import { formatDateTime } from '@/utils/format'

// Account state as a dot and one word. The reason (or the end of an
// automatic lock) goes into the tooltip, never into the chip.
const props = defineProps({
  user: { type: Object, required: true }
})
const { t, locale } = useI18n()

const status = computed(() => userStatus(props.user))
const tooltip = computed(() => {
  const s = status.value
  if (s.key === 'lockedAuto') return t('users.status.LockedUntil', { time: formatDateTime(s.until, locale.value) })
  return s.reason || undefined
})
</script>

<template>
  <span :class="['badge', 'badge-dot', 'badge-' + status.badge]" :title="tooltip" v-text="t('users.status.' + status.key)" />
</template>
