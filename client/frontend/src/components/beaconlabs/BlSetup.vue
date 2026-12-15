<script setup>
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlTables from './BlTables.vue'
import { useBeaconLabs } from './context'

// Shown while the page is switched on but the proxy server or the plugin
// database are missing. The settings themselves live in
// Settings -> Integrations; this screen says what is left and can test.
const props = defineProps({
  missing: { type: Array, default: () => [] }
})
const emit = defineEmits(['changed'])
const { t } = useI18n()
const bl = useBeaconLabs()

const testing = ref(false)
const test = ref(null)

const steps = computed(() => {
  const s = bl.ctx.status || {}
  const proxies = (s.proxyServers || []).map(p => p.name || p.identifier).join(', ')
  return [
    { id: 'enable', done: true, detail: '' },
    { id: 'proxy', done: props.missing.indexOf('proxy') === -1, detail: proxies },
    { id: 'database', done: props.missing.indexOf('database') === -1, detail: '' },
    { id: 'test', done: !!(test.value && test.value.ok), detail: '' }
  ]
})

async function runTest() {
  testing.value = true
  try {
    test.value = await bl.api.beaconlabs.testConnection()
  } finally {
    testing.value = false
  }
}
</script>

<template>
  <section class="card bl-setup">
    <div class="bl-setup-intro">
      <h2 class="bl-setup-title" v-text="t('beaconlabs.setup.Title')" />
      <p class="bl-setup-text" v-text="t('beaconlabs.setup.Text')" />
    </div>
    <ol class="bl-steps">
      <li v-for="step in steps" :key="step.id" :class="['bl-step', step.done ? 'is-done' : '']">
        <span class="bl-step-mark" aria-hidden="true"><icon v-if="step.done" name="check" /></span>
        <div class="bl-step-body">
          <span class="bl-step-title">
            {{ t('beaconlabs.setup.steps.' + step.id) }}
            <span class="sr-only" v-text="step.done ? t('beaconlabs.setup.Done') : t('beaconlabs.setup.Open')" />
          </span>
          <span class="bl-step-detail truncate" v-text="step.detail || t('beaconlabs.setup.hints.' + step.id)" />
        </div>
      </li>
    </ol>

    <div v-if="test" :class="['bl-test-result', test.ok ? 'is-ok' : 'is-error']" role="status">
      <p class="bl-test-line">
        <span :class="['badge', 'badge-dot', test.ok ? 'badge-success' : 'badge-error']" v-text="test.ok ? t('beaconlabs.setup.Connected') : t('beaconlabs.setup.Failed')" />
        <span v-if="test.error" class="bl-test-error" v-text="test.error" />
      </p>
      <bl-tables v-if="test.tables && Object.keys(test.tables).length" :tables="test.tables" />
    </div>

    <div class="bl-setup-actions">
      <router-link v-if="bl.canSettings.value" class="button primary" :to="{ name: 'Settings', hash: '#integrations' }"><icon name="settings" />{{ t('beaconlabs.setup.OpenIntegrations') }}</router-link>
      <btn v-if="bl.canSettings.value" :disabled="testing" @click="runTest()"><icon :name="testing ? 'loading' : 'bl-database'" :spin="testing" />{{ t('beaconlabs.setup.Test') }}</btn>
      <btn variant="text" @click="emit('changed')"><icon name="reload" />{{ t('beaconlabs.setup.CheckAgain') }}</btn>
      <p v-if="!bl.canSettings.value" class="bl-setup-ask" v-text="t('beaconlabs.setup.AskAdmin')" />
    </div>
  </section>
</template>
