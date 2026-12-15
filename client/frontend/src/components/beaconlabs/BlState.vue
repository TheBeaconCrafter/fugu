<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import { errorKind } from '@/utils/beaconlabs'

// One-line inline state inside a card: error (by kind), empty or loading.
const props = defineProps({
  error: { type: Object, default: () => null },
  empty: { type: String, default: () => '' },
  retry: { type: Boolean, default: () => true }
})
defineEmits(['retry'])

const { t } = useI18n()
const kind = computed(() => (props.error ? errorKind(props.error) : 'empty'))
const icons = { setup: 'settings', missing: 'no-results', readonly: 'lock', forbidden: 'lock', invalid: 'offline-alert', notfound: 'no-results', down: 'offline-alert', empty: 'no-results' }
</script>

<template>
  <div :class="['bl-state', 'bl-state-' + kind]" :role="error ? 'alert' : undefined">
    <icon :name="icons[kind]" />
    <span class="bl-state-text">
      <template v-if="kind === 'empty'">{{ empty }}</template>
      <template v-else-if="kind === 'invalid' && error.msg">{{ error.msg }}</template>
      <template v-else>{{ t('beaconlabs.errors.' + kind) }}</template>
    </span>
    <router-link v-if="kind === 'setup' && $api.auth.hasScope('beaconlabs.settings')" class="bl-state-action" :to="{ name: 'Settings', hash: '#integrations' }" v-text="t('beaconlabs.OpenSettings')" />
    <button v-else-if="retry && (kind === 'down' || kind === 'notfound')" type="button" class="bl-state-action" @click="$emit('retry')" v-text="t('beaconlabs.Retry')" />
  </div>
</template>
