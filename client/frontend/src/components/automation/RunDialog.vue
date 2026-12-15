<script setup>
import { ref, computed, inject, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import GameBanner from '@/components/server/GameBanner.vue'
import { loadAllServers } from './lookups'
import { apiError, resolveTargets } from '@/utils/automations'

// "Run now" dialog: optionally a subset of the targets and variable overrides.
const props = defineProps({
  modelValue: { type: Boolean, required: true },
  automation: { type: Object, default: () => null }
})
const emit = defineEmits(['update:modelValue', 'started'])

const { t } = useI18n()
const api = inject('api')
const router = useRouter()

const servers = ref(null)
const selected = ref([])
const variables = ref({})
const subset = ref(false)
const busy = ref(false)
const error = ref('')

const targets = computed(() => resolveTargets(props.automation && props.automation.targets, servers.value || []))
const varNames = computed(() => Object.keys((props.automation && props.automation.variables) || {}))

watch(() => props.modelValue, async open => {
  if (!open || !props.automation) return
  error.value = ''
  subset.value = false
  variables.value = { ...(props.automation.variables || {}) }
  selected.value = []
  if (servers.value === null) {
    try {
      servers.value = await loadAllServers(api)
    } catch {
      servers.value = []
    }
  }
  selected.value = targets.value.map(s => s.id)
}, { immediate: true })

function toggle(id) {
  const i = selected.value.indexOf(id)
  if (i === -1) selected.value.push(id)
  else selected.value.splice(i, 1)
}

function close() {
  emit('update:modelValue', false)
}

async function start() {
  busy.value = true
  error.value = ''
  try {
    const options = {}
    if (subset.value) options.servers = [...selected.value]
    const changed = {}
    for (const k of varNames.value) {
      if (variables.value[k] !== props.automation.variables[k]) changed[k] = variables.value[k]
    }
    if (Object.keys(changed).length) options.variables = changed
    const run = await api.automation.run(props.automation.id, options)
    emit('started', run)
    close()
    router.push({ name: 'AutomationRun', params: { runId: run.id } })
  } catch (e) {
    const err = apiError(e)
    error.value = err.code ? t('errors.' + err.code, err) : t('errors.ErrUnknownError')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <overlay :model-value="modelValue" closable :title="t('automations.RunNowTitle', { name: automation ? automation.name : '' })" class="automation-run-dialog" @update:modelValue="emit('update:modelValue', $event)">
    <p class="dialog-lead" v-text="t('automations.RunNowLead')" />
    <label class="check-row subset-toggle">
      <input v-model="subset" type="checkbox" />
      <span v-text="t('automations.RunSubset')" />
    </label>
    <div v-if="subset" class="check-list">
      <p v-if="servers === null" class="text-subtle" v-text="t('common.Loading')" />
      <p v-else-if="targets.length === 0" class="text-subtle" v-text="t('automations.NoMatchingServers')" />
      <label v-for="s in targets" :key="s.id" class="check-row server-check">
        <input type="checkbox" :checked="selected.indexOf(s.id) !== -1" @change="toggle(s.id)" />
        <game-banner :server="s" size="thumb" />
        <span class="check-text">
          <span class="truncate" v-text="s.name" />
          <span class="truncate text-subtle" v-text="s.node ? s.node.name : ''" />
        </span>
      </label>
    </div>
    <template v-if="varNames.length">
      <h3 class="section-title" v-text="t('automations.Variables')" />
      <div class="var-grid">
        <label v-for="k in varNames" :key="k" class="mini-field">
          <span class="mini-label" v-text="k" />
          <input v-model="variables[k]" class="mini-input" type="text" />
        </label>
      </div>
    </template>
    <p v-if="error" class="form-error" role="alert"><icon name="offline-alert" />{{ error }}</p>
    <div class="form-actions">
      <btn variant="text" @click="close()" v-text="t('common.Cancel')" />
      <span class="spacer" />
      <btn color="primary" :disabled="busy || (subset && selected.length === 0)" @click="start()">
        <icon :name="busy ? 'loading' : 'play'" :spin="busy" />{{ t('automations.RunNow') }}
      </btn>
    </div>
  </overlay>
</template>
