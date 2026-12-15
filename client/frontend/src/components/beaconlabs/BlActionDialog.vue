<script setup>
import { ref, reactive, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { ACTION_FIELDS, DEFENSE_MODES, DURATION_PRESETS, REPORT_STATUSES, stripAnsi } from '@/utils/beaconlabs'
import { useBeaconLabs } from './context'

// One dialog for every console action: a small form built from the action's
// fields (utils/beaconlabs.js ACTION_FIELDS), then the command that ran and
// the proxy console's answer.
const props = defineProps({
  modelValue: { type: Boolean, default: () => false },
  action: { type: String, default: () => '' },
  // prefilled values, e.g. { player: 'Alice' } or { reportId: 4, status: 'RESOLVED' }
  preset: { type: Object, default: () => ({}) }
})
const emit = defineEmits(['update:modelValue', 'done'])
const { t } = useI18n()
const bl = useBeaconLabs()

const form = reactive({})
const durationChoice = ref('1d')
const fieldError = ref('')
const running = ref(false)
const result = ref(null)

const fields = computed(() => ACTION_FIELDS[props.action] || [])
const has = f => fields.value.indexOf(f) !== -1
const destructive = computed(() => ['ban', 'mute', 'kick', 'clearPunishments'].indexOf(props.action) !== -1 || (props.action === 'antiAbuseBlacklist' && props.preset.enabled !== false))
const fixedPlayer = computed(() => !!props.preset.player && has('player'))
const reasonLabel = computed(() => {
  if (props.action === 'broadcast') return t('beaconlabs.action.Message')
  if (props.action === 'reportStatus') return t('beaconlabs.action.Note')
  return t('beaconlabs.action.Reason')
})
const TOGGLES = ['antiAbuseWhitelist', 'antiAbuseBlacklist', 'maintenance', 'whitelist', 'featherDebug']
const actionLabel = computed(() => (TOGGLES.indexOf(props.action) !== -1 && props.preset.enabled === false ? t('beaconlabs.actionsOff.' + props.action) : t('beaconlabs.actions.' + props.action)))
const title = computed(() => {
  const name = props.preset.player || props.preset.target || ''
  const label = actionLabel.value
  return name ? t('beaconlabs.action.TitleFor', { action: label, name }) : label
})

watch(() => props.modelValue, open => {
  if (!open) return
  Object.keys(form).forEach(k => delete form[k])
  Object.assign(form, { player: '', reason: '', duration: '', reasonKey: '', server: '', status: 'RESOLVED', target: '', mode: 'normal', enabled: true }, props.preset)
  durationChoice.value = props.preset.duration ? 'custom' : (props.action === 'mute' ? '1h' : '1d')
  if (props.action === 'warn' && !form.reasonKey && bl.predefinedReasons.value.length) form.reasonKey = bl.predefinedReasons.value[0].key
  fieldError.value = ''
  result.value = null
})

function close() {
  emit('update:modelValue', false)
}

async function submit() {
  fieldError.value = ''
  const payload = { ...form }
  if (has('duration')) payload.duration = durationChoice.value === 'custom' ? form.duration : durationChoice.value
  running.value = true
  try {
    result.value = await bl.runAction(props.action, payload)
    emit('done', props.action)
  } catch (e) {
    if (e && e.field) fieldError.value = e.field
  } finally {
    running.value = false
  }
}

function reasonOption(r) {
  const parts = [r.reason || r.key]
  if (r.type) parts.push(t('beaconlabs.types.' + r.type))
  if (r.duration) parts.push(r.duration)
  return parts.join(' · ')
}
</script>

<template>
  <overlay :model-value="modelValue" :title="title" closable class="bl-action-overlay" @update:modelValue="emit('update:modelValue', $event)">
    <form v-if="!result" class="bl-action-form" @submit.prevent="submit()">
      <p v-if="fixedPlayer" class="bl-action-target">
        <span class="text-muted" v-text="t('beaconlabs.Player')" />
        <strong v-text="form.player" />
      </p>
      <label v-else-if="has('player')" class="bl-field">
        <span class="bl-field-label" v-text="action === 'send' || action === 'proxyTransfer' ? t('beaconlabs.action.PlayerOrAll') : t('beaconlabs.Player')" />
        <input v-model="form.player" class="bl-input" autocomplete="off" spellcheck="false" :aria-invalid="fieldError === 'player'" />
        <span v-if="fieldError === 'player'" class="bl-field-error" v-text="t('beaconlabs.invalid.player')" />
      </label>

      <label v-if="has('target') && !preset.target" class="bl-field">
        <span class="bl-field-label" v-text="t('beaconlabs.action.Target')" />
        <input v-model="form.target" class="bl-input" autocomplete="off" spellcheck="false" :placeholder="t('beaconlabs.action.TargetPlaceholder')" />
        <span v-if="fieldError === 'target'" class="bl-field-error" v-text="t('beaconlabs.invalid.target')" />
      </label>

      <div v-if="has('duration')" class="bl-field">
        <span class="bl-field-label" v-text="t('beaconlabs.action.Duration')" />
        <div class="segmented bl-wrap-segmented" role="radiogroup" :aria-label="t('beaconlabs.action.Duration')">
          <button v-for="d in DURATION_PRESETS" :key="d" type="button" role="radio" :aria-checked="durationChoice === d" :class="['segment', durationChoice === d ? 'active' : '']" @click="durationChoice = d" v-text="d === 'permanent' ? t('beaconlabs.Permanent') : d" />
          <button type="button" role="radio" :aria-checked="durationChoice === 'custom'" :class="['segment', durationChoice === 'custom' ? 'active' : '']" @click="durationChoice = 'custom'" v-text="t('beaconlabs.action.Custom')" />
        </div>
        <input v-if="durationChoice === 'custom'" v-model="form.duration" class="bl-input" placeholder="45m, 12h, 2mo" autocomplete="off" spellcheck="false" :aria-label="t('beaconlabs.action.CustomDuration')" />
        <span v-if="fieldError === 'duration'" class="bl-field-error" v-text="t('beaconlabs.invalid.duration')" />
      </div>

      <label v-if="has('reasonKey')" class="bl-field">
        <span class="bl-field-label" v-text="t('beaconlabs.action.PredefinedReason')" />
        <span class="select-input">
          <select v-model="form.reasonKey">
            <option v-for="r in bl.predefinedReasons.value" :key="r.key" :value="r.key" v-text="reasonOption(r)" />
          </select>
        </span>
        <span v-if="bl.predefinedReasons.value.length === 0" class="bl-field-hint" v-text="t('beaconlabs.action.NoPredefinedReasons')" />
        <span v-if="fieldError === 'reasonKey'" class="bl-field-error" v-text="t('beaconlabs.invalid.reasonKey')" />
      </label>

      <div v-if="has('status')" class="bl-field">
        <span class="bl-field-label" v-text="t('beaconlabs.Status')" />
        <div class="segmented bl-wrap-segmented" role="radiogroup" :aria-label="t('beaconlabs.Status')">
          <button v-for="s in REPORT_STATUSES" :key="s" type="button" role="radio" :aria-checked="form.status === s" :class="['segment', form.status === s ? 'active' : '']" @click="form.status = s" v-text="t('beaconlabs.reportStatus.' + s)" />
        </div>
      </div>

      <div v-if="has('mode')" class="bl-field">
        <span class="bl-field-label" v-text="t('beaconlabs.antiabuse.DefenseMode')" />
        <div class="segmented" role="radiogroup">
          <button v-for="m in DEFENSE_MODES" :key="m" type="button" role="radio" :aria-checked="form.mode === m" :class="['segment', form.mode === m ? 'active' : '']" @click="form.mode = m" v-text="t('beaconlabs.mode.' + m)" />
        </div>
      </div>

      <label v-if="has('server')" class="bl-field">
        <span class="bl-field-label" v-text="action === 'proxyTransfer' ? t('beaconlabs.action.ProxyId') : t('beaconlabs.action.BackendServer')" />
        <input v-model="form.server" class="bl-input" autocomplete="off" spellcheck="false" :placeholder="action === 'proxyTransfer' ? 'proxy-2' : 'lobby'" />
        <span v-if="fieldError === 'server'" class="bl-field-error" v-text="t('beaconlabs.invalid.server')" />
      </label>

      <label v-if="has('reason')" class="bl-field">
        <span class="bl-field-label" v-text="reasonLabel" />
        <input v-model="form.reason" class="bl-input" maxlength="255" autocomplete="off" />
        <span v-if="fieldError === 'reason'" class="bl-field-error" v-text="t('beaconlabs.invalid.reason')" />
      </label>

      <p v-if="action === 'reloadProxy'" class="bl-action-note" v-text="t('beaconlabs.action.ReloadProxyNote')" />

      <div class="bl-dialog-actions">
        <btn variant="text" @click="close()">{{ t('common.Cancel') }}</btn>
        <btn :color="destructive ? 'error' : 'primary'" :disabled="running" @click="submit()">
          <icon v-if="running" name="loading" spin />{{ actionLabel }}
        </btn>
      </div>
    </form>

    <div v-else class="bl-action-result">
      <p class="bl-action-sent"><icon name="check" />{{ t('beaconlabs.action.Sent') }}</p>
      <code class="bl-command">{{ result.command }}</code>
      <pre v-if="result.output && result.output.length" class="bl-console"><template v-for="(line, i) in result.output" :key="i">{{ stripAnsi(line) }}
</template></pre>
      <p v-else class="bl-action-note" v-text="t('beaconlabs.action.NoOutput')" />
      <div class="bl-dialog-actions">
        <btn color="primary" @click="close()">{{ t('beaconlabs.Done') }}</btn>
      </div>
    </div>
  </overlay>
</template>
