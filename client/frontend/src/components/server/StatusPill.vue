<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

// Status pill for a server: online / offline / installing / loading / unknown
const props = defineProps({
  status: { type: String, default: () => undefined }
})

const { t } = useI18n()

const variant = computed(() => {
  switch (props.status) {
    case 'online': return 'badge-success'
    case 'installing': return 'badge-warning'
    case 'offline': return ''
    default: return 'badge-unknown'
  }
})

const label = computed(() => {
  switch (props.status) {
    case 'online': return t('common.Online')
    case 'offline': return t('common.Offline')
    case 'installing': return t('common.Installing')
    case 'loading': return t('common.Loading')
    default: return t('common.Unknown')
  }
})
</script>

<template>
  <span :class="['badge', 'badge-dot', 'status-pill', variant, status === 'loading' ? 'is-loading' : '']" :data-status="status || 'unknown'" v-text="label" />
</template>
