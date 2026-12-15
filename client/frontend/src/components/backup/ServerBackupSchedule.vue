<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import ScheduleFields from './ScheduleFields.vue'
import { POLICY_FORMATS, scheduleError, scheduleForm } from '@/utils/backups'
import { apiError } from '@/utils/automations'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// Backup policy of one server: schedule, retention, target, format, commands.
const props = defineProps({
  server: { type: Object, required: true },
  capabilities: { type: Object, default: () => null }
})
const emit = defineEmits(['saved'])

const { t, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')

const policy = ref(null)
const saved = ref('')
const targets = ref([])
const saving = ref(false)
const error = ref('')
const canEdit = computed(() => props.server.hasScope('server.backup.schedule'))
const caps = computed(() => props.capabilities || { fuguBackups: true, formats: POLICY_FORMATS, liveBackup: true, deleteLocalAfterUpload: true, reachable: true })
const formats = computed(() => (caps.value.formats && caps.value.formats.length ? caps.value.formats : ['tar.gz']))
const dirty = computed(() => policy.value && JSON.stringify(body()) !== saved.value)
const canCommand = computed(() => props.server.hasScope('server.console.send'))
// switching stopServer on needs both power scopes (the API rejects it otherwise)
const canStop = computed(() => props.server.hasScope('server.stop') && props.server.hasScope('server.start'))

const EDITABLE = ['enabled', 'schedule', 'intervalMinutes', 'timezone', 'keepLast', 'maxAgeDays', 'preCommand', 'postCommand', 'commandDelaySeconds', 'stopServer', 'format', 'targetId', 'keepLocal']

function body() {
  const out = {}
  for (const k of EDITABLE) out[k] = policy.value[k]
  out.format = out.format || 'tar.gz'
  out.targetId = out.targetId ? Number(out.targetId) : null
  out.keepLocal = out.targetId ? !!out.keepLocal : true
  out.keepLast = Number(out.keepLast) || 0
  out.maxAgeDays = Number(out.maxAgeDays) || 0
  out.commandDelaySeconds = Number(out.commandDelaySeconds) || 0
  out.timezone = (out.timezone || '').trim()
  return out
}

onMounted(async () => {
  policy.value = await api.server.getBackupPolicy(props.server.id)
  if (policy.value.keepLocal === undefined) policy.value.keepLocal = true
  saved.value = JSON.stringify(body())
  if (canEdit.value) {
    try { targets.value = (await api.server.getBackupTargets(props.server.id)) || [] } catch { targets.value = [] }
  }
})

async function save() {
  if (scheduleError(scheduleForm(policy.value))) return
  saving.value = true
  error.value = ''
  try {
    const b = body()
    // the API refuses command and stop changes without the matching scopes
    if (!canCommand.value) { delete b.preCommand; delete b.postCommand }
    const res = await api.server.updateBackupPolicy(props.server.id, b)
    policy.value = { ...policy.value, ...res }
    saved.value = JSON.stringify(body())
    toast.success(t('backups.PolicySaved'))
    emit('saved', res)
  } catch (e) {
    const ae = apiError(e)
    error.value = ae.field ? `${ae.field}: ${ae.msg}` : (ae.msg || t('errors.ErrUnknownError'))
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <section class="card backup-schedule">
    <div class="card-header">
      <div>
        <h2 class="card-title" v-text="t('backups.Schedule')" />
        <p v-if="policy && policy.enabled && policy.nextRunAt" class="card-subtitle" :title="formatDateTime(policy.nextRunAt, locale)">{{ t('backups.NextRun', { when: formatRelativeTime(policy.nextRunAt, locale) }) }}</p>
        <p v-else-if="policy && policy.lastRunAt" class="card-subtitle" :title="formatDateTime(policy.lastRunAt, locale)">{{ t('backups.LastRun', { when: formatRelativeTime(policy.lastRunAt, locale) }) }}</p>
      </div>
    </div>
    <div v-if="!policy" aria-busy="true" class="stack"><span v-for="i in 3" :key="i" class="skeleton" style="height: 2.25rem" /></div>
    <form v-else class="backup-policy-form" @submit.prevent="save()">
      <p v-if="capabilities && capabilities.reachable === false" class="inline-note warn-note"><icon name="offline-alert" />{{ t('backups.NodeUnreachable') }}</p>
      <label class="switch-wrapper">
        <input v-model="policy.enabled" type="checkbox" :disabled="!canEdit" />
        <span :class="['switch', !canEdit ? 'disabled' : '']" />
        <div class="label" v-text="t('backups.ScheduleEnabled')" />
      </label>
      <template v-if="policy.enabled">
        <schedule-fields :policy="policy" :disabled="!canEdit" />

        <div class="field-grid">
          <label class="mini-field">
            <span class="mini-label" v-text="t('backups.Target')" />
            <span class="select-input">
              <select v-model="policy.targetId" :disabled="!canEdit">
                <option :value="null" v-text="t('backups.NodeOnly')" />
                <option v-for="tg in targets" :key="tg.id" :value="tg.id" v-text="tg.name" />
                <option v-if="policy.targetId && !targets.some(x => x.id === policy.targetId)" :value="policy.targetId" v-text="t('backups.TargetNumber', { id: policy.targetId })" />
              </select>
            </span>
          </label>
          <label class="mini-field">
            <span class="mini-label" v-text="t('backups.Format')" />
            <span class="select-input">
              <select v-model="policy.format" :disabled="!canEdit || formats.length < 2">
                <option v-if="!policy.format" value="" v-text="'tar.gz'" />
                <option v-for="f in formats" :key="f" :value="f" v-text="f" />
              </select>
            </span>
          </label>
        </div>
        <p v-if="!caps.fuguBackups" class="mini-hint" v-text="t('backups.UpstreamNodeHint')" />

        <label v-if="policy.targetId" class="switch-wrapper">
          <input v-model="policy.keepLocal" type="checkbox" :disabled="!canEdit || !caps.deleteLocalAfterUpload" />
          <span :class="['switch', (!canEdit || !caps.deleteLocalAfterUpload) ? 'disabled' : '']" />
          <div class="label" v-text="t('backups.KeepLocal')" />
          <div class="hint" v-text="caps.deleteLocalAfterUpload ? t('backups.KeepLocalHint') : t('backups.KeepLocalUpstream')" />
        </label>
        <label class="switch-wrapper">
          <input v-model="policy.stopServer" type="checkbox" :disabled="!canEdit || (!canStop && !policy.stopServer)" />
          <span :class="['switch', (!canEdit || (!canStop && !policy.stopServer)) ? 'disabled' : '']" />
          <div class="label" v-text="t('backups.StopServer')" />
          <div class="hint" v-text="caps.liveBackup ? t('backups.StopServerHint') : t('backups.StopServerUpstream')" />
        </label>

        <details class="step-advanced" :open="!!(policy.preCommand || policy.postCommand)">
          <summary v-text="t('backups.Commands')" />
          <div class="field-grid commands-grid">
            <label class="mini-field">
              <span class="mini-label" v-text="t('backups.PreCommand')" />
              <input v-model="policy.preCommand" class="mini-input mono-input" type="text" maxlength="1024" placeholder="save-all" :disabled="!canEdit || !canCommand" />
            </label>
            <label class="mini-field">
              <span class="mini-label" v-text="t('backups.PostCommand')" />
              <input v-model="policy.postCommand" class="mini-input mono-input" type="text" maxlength="1024" placeholder="save-on" :disabled="!canEdit || !canCommand" />
            </label>
            <label class="mini-field">
              <span class="mini-label" v-text="t('backups.CommandDelay')" />
              <input v-model.number="policy.commandDelaySeconds" class="mini-input num-input" type="number" min="0" max="600" :disabled="!canEdit || !canCommand" />
            </label>
          </div>
          <p class="mini-hint" v-text="t('backups.CommandsHint')" />
        </details>
      </template>

      <p v-if="error" class="form-error" role="alert"><icon name="offline-alert" />{{ error }}</p>
      <div v-if="canEdit && (dirty || saving)" class="form-actions">
        <btn color="primary" :disabled="saving || !dirty" @click="save()"><icon :name="saving ? 'loading' : 'save'" :spin="saving" />{{ t('backups.SaveSchedule') }}</btn>
      </div>
    </form>
  </section>
</template>
