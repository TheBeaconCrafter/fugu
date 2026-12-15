<script setup>
import StatusPill from './StatusPill.vue'
import useServerStatus from './useServerStatus'

const props = defineProps({
  server: { type: Object, required: true }
})

const status = useServerStatus(props.server)
</script>

<template>
  <status-pill v-if="server.hasScope('server.status')" class="status" :status="status || 'loading'" />
</template>
