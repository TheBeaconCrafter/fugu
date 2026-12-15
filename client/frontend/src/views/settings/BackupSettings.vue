<script setup>
// Fugu: backup targets and the panel backup schedule (Backups tab).
// Targets are saved from their dialog; the panel policy reports its unsaved
// changes to the page's settings registry. See docs/features/backups.md.
import { ref, computed, inject, onMounted, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import SecretField from '@/components/settings/SecretField.vue'
import SettingsSection from '@/components/settings/SettingsSection.vue'
import { formatBytes, formatDateTime, formatRelativeTime } from '@/utils/format.js'
import {
  SCHEDULE_PRESETS,
  TARGET_TYPES,
  formatDuration,
  hasRunningJob,
  policyChangeCount,
  policyForm,
  policyPayload,
  targetChoices,
  targetForm,
  targetLocation,
  targetPayload,
  validatePolicyForm,
  validateTargetForm,
  weekdayChoices
} from '@/utils/backupSettings.js'

const { t, te, locale } = useI18n()
const api = inject('api')
const events = inject('events')
const toast = inject('toast')
const registry = inject('settingsRegistry')

const canViewTargets = api.auth.hasScope('backups.targets.view')
const canEditTargets = api.auth.hasScope('backups.targets.edit')
const canPanel = api.auth.hasScope('backups.panel')

function errorText(id) {
  if (!id) return undefined
  const k = 'settings.backups.errors.' + id
  return te(k) ? t(k) : t('settings.errors.' + id)
}

function apiError(e, fallback) {
  return (e && e.response && e.response.data && e.response.data.error && e.response.data.error.msg) || (e && e.msg) || fallback
}

// --- targets ---------------------------------------------------------------------

const targets = ref([])
const targetsState = ref('loading')

async function loadTargets() {
  if (!canViewTargets && !canPanel) return
  targetsState.value = 'loading'
  try {
    targets.value = (await api.backup.getTargets()) || []
    targetsState.value = 'ready'
  } catch {
    targetsState.value = 'failed'
  }
}

const editing = ref(false)
const editTarget = ref(null)
const tForm = ref(targetForm())
const tPassword = ref(null)
const tShowErrors = ref(false)
const tSaving = ref(false)
const tTesting = ref(false)
const tTest = ref(null)
const tServerError = ref('')

const tErrors = computed(() => validateTargetForm(tForm.value))
const typeChoices = computed(() => TARGET_TYPES.map(value => ({ value, label: t('settings.backups.types.' + value) })))

function tErr(field) {
  if (!tShowErrors.value && tForm.value[field] === targetForm(editTarget.value)[field]) return undefined
  return errorText(tErrors.value[field])
}

function openTarget(target) {
  editTarget.value = target || null
  tForm.value = targetForm(target)
  tPassword.value = null
  tShowErrors.value = false
  tTest.value = null
  tServerError.value = ''
  editing.value = true
}

function setT(field, value) {
  tForm.value = { ...tForm.value, [field]: value }
  tTest.value = null
}

async function saveTarget() {
  if (Object.keys(tErrors.value).length > 0) {
    tShowErrors.value = true
    return
  }
  tSaving.value = true
  tServerError.value = ''
  try {
    const body = targetPayload(tForm.value, tPassword.value, !!editTarget.value)
    if (editTarget.value) await api.backup.updateTarget(editTarget.value.id, body)
    else await api.backup.createTarget(body)
    editing.value = false
    toast.success(t('settings.backups.TargetSaved'))
    await loadTargets()
  } catch (e) {
    tServerError.value = apiError(e, t('settings.backups.SaveFailed'))
  } finally {
    tSaving.value = false
  }
}

async function testTarget() {
  if (Object.keys(tErrors.value).length > 0) {
    tShowErrors.value = true
    return
  }
  tTesting.value = true
  tTest.value = null
  try {
    const body = targetPayload(tForm.value, tPassword.value, !!editTarget.value)
    tTest.value = editTarget.value
      ? await api.backup.testTarget(editTarget.value.id, body)
      : await api.backup.testNewTarget({ ...body, type: tForm.value.type })
  } catch (e) {
    tTest.value = { ok: false, error: apiError(e, t('settings.backups.TestFailed')) }
  } finally {
    tTesting.value = false
  }
}

function deleteTarget() {
  const target = editTarget.value
  events.emit(
    'confirm',
    { title: t('settings.backups.DeleteTitle', { name: target.name }), body: t('settings.backups.DeleteBody') },
    {
      text: t('settings.backups.Delete'),
      icon: 'delete',
      color: 'error',
      action: async () => {
        try {
          await api.backup.deleteTarget(target.id)
          editing.value = false
          await loadTargets()
        } catch (e) {
          tServerError.value = e && e.response && e.response.status === 409 ? t('settings.backups.TargetInUse') : apiError(e, t('settings.backups.SaveFailed'))
        }
      }
    },
    { color: 'neutral' }
  )
}

// --- panel policy ---------------------------------------------------------------

const policy = ref(null)
const policyState = ref('loading')
const pInitial = ref(policyForm())
const pForm = ref(policyForm())
const pShowErrors = ref(false)
const jobs = ref([])
const running = ref(false)
let poll = null

const pErrors = computed(() => validatePolicyForm(pForm.value))
const pCount = computed(() => policyChangeCount(pInitial.value, pForm.value))
const presetChoices = computed(() => SCHEDULE_PRESETS.map(value => ({ value, label: t('settings.backups.presets.' + value) })))
const weekdays = computed(() => weekdayChoices(locale.value))
const policyTargets = computed(() => targetChoices(targets.value, t('settings.backups.PanelFolder')))

function pErr(field) {
  const source = field === 'schedule' ? ['preset', 'time', 'cron'] : [field]
  const changed = source.some(k => pForm.value[k] !== pInitial.value[k])
  if (!pShowErrors.value && !changed) return undefined
  return errorText(pErrors.value[field])
}

function setP(field, value) {
  pForm.value = { ...pForm.value, [field]: value }
}

async function loadPolicy() {
  if (!canPanel) return
  policyState.value = 'loading'
  try {
    const [p, j] = await Promise.all([
      api.backup.getPanelPolicy(),
      api.backup.getJobs({ kind: 'panel-backup', limit: 5 }).catch(() => ({ jobs: [] }))
    ])
    policy.value = p
    pInitial.value = policyForm(p)
    pForm.value = policyForm(p)
    jobs.value = (j && j.jobs) || []
    policyState.value = 'ready'
    if (hasRunningJob(jobs.value)) startPolling()
  } catch {
    policyState.value = 'failed'
  }
}

async function refreshJobs() {
  try {
    const j = await api.backup.getJobs({ kind: 'panel-backup', limit: 5 })
    jobs.value = (j && j.jobs) || []
  } catch {
    // keep the last list
  }
  if (!hasRunningJob(jobs.value)) stopPolling()
}

function startPolling() {
  if (poll) return
  poll = setInterval(refreshJobs, 3000)
}

function stopPolling() {
  if (poll) clearInterval(poll)
  poll = null
}

async function runNow() {
  running.value = true
  try {
    await api.backup.runPanelBackup()
    await refreshJobs()
    startPolling()
  } finally {
    running.value = false
  }
}

const off = canPanel
  ? registry.register('panel-backups', {
    isDirty: () => policyState.value === 'ready' && pCount.value > 0,
    count: () => (policyState.value === 'ready' ? pCount.value : 0),
    validate: () => {
      const ok = Object.keys(pErrors.value).length === 0
      if (!ok) pShowErrors.value = true
      return ok
    },
    save: async () => {
      const body = policyPayload(pInitial.value, pForm.value)
      if (Object.keys(body).length === 0) return
      const saved = await api.backup.updatePanelPolicy(body)
      policy.value = saved
      pInitial.value = policyForm(saved)
      pForm.value = policyForm(saved)
      pShowErrors.value = false
    },
    discard: () => {
      pForm.value = { ...pInitial.value }
      pShowErrors.value = false
    }
  })
  : () => {}

onBeforeUnmount(() => {
  off()
  stopPolling()
})

function jobStatusClass(job) {
  if (job.status === 'success') return 'badge-success'
  if (job.status === 'failed') return 'badge-error'
  return 'badge-info'
}

function jobMeta(job) {
  const parts = []
  if (job.status === 'running') parts.push(t('settings.backups.Started', { when: formatRelativeTime(job.startedAt, locale.value) }))
  else parts.push(formatRelativeTime(job.finishedAt || job.startedAt, locale.value))
  if (job.size) parts.push(formatBytes(job.size, locale.value))
  if (job.durationMs) parts.push(formatDuration(job.durationMs))
  parts.push(job.targetName || t('settings.backups.PanelFolder'))
  return parts.join(' · ')
}

async function download(job) {
  try {
    const blob = await api.backup.downloadPanelBackup(job.id)
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = job.fileName || `panel-backup-${job.id}.tar.gz`
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch (e) {
    toast.error(apiError(e, t('settings.backups.DownloadFailed')))
  }
}

onMounted(() => {
  loadTargets()
  loadPolicy()
})
</script>

<template>
  <settings-section v-if="canViewTargets" :title="t('settings.backups.TargetsTitle')" :description="t('settings.backups.TargetsDescription')">
    <div v-if="targetsState === 'loading'" class="bk-skeleton"><span class="skeleton" /><span class="skeleton" /></div>
    <p v-else-if="targetsState === 'failed'" class="settings-inline-state">
      <icon name="offline-alert" />
      <span v-text="t('settings.backups.TargetsFailed')" />
      <btn variant="text" @click="loadTargets()" v-text="t('settings.Retry')" />
    </p>
    <template v-else>
      <p v-if="targets.length === 0" class="settings-inline-state bk-empty">
        <icon name="settings-target" />
        <span v-text="t('settings.backups.NoTargets')" />
      </p>
      <ul v-else class="bk-list">
        <li v-for="target in targets" :key="target.id" class="bk-row">
          <div class="bk-row-text">
            <span class="bk-row-name truncate" v-text="target.name" />
            <span class="bk-row-meta truncate" :title="targetLocation(target)" v-text="[t('settings.backups.types.' + target.type), targetLocation(target)].filter(Boolean).join(' · ')" />
          </div>
          <btn v-if="canEditTargets" variant="text" :aria-label="t('settings.backups.EditTarget', { name: target.name })" @click="openTarget(target)" v-text="t('settings.backups.Edit')" />
        </li>
      </ul>
    </template>
    <template v-if="canEditTargets && targetsState === 'ready'" #actions>
      <btn @click="openTarget(null)"><icon name="plus" />{{ t('settings.backups.AddTarget') }}</btn>
    </template>
  </settings-section>

  <settings-section v-if="canPanel" :title="t('settings.backups.PanelTitle')" :description="t('settings.backups.PanelDescription')">
    <template v-if="policyState === 'ready' && policy" #intro>
      <dl class="bk-facts">
        <div v-if="pInitial.enabled && policy.nextRunAt"><dt v-text="t('settings.backups.NextRun')" /><dd :title="formatDateTime(policy.nextRunAt, locale)" v-text="formatRelativeTime(policy.nextRunAt, locale)" /></div>
        <div v-if="policy.lastRunAt"><dt v-text="t('settings.backups.LastRun')" /><dd :title="formatDateTime(policy.lastRunAt, locale)" v-text="formatRelativeTime(policy.lastRunAt, locale)" /></div>
      </dl>
    </template>

    <div v-if="policyState === 'loading'" class="bk-skeleton"><span class="skeleton" /><span class="skeleton" /><span class="skeleton" /></div>
    <p v-else-if="policyState === 'failed'" class="settings-inline-state">
      <icon name="offline-alert" />
      <span v-text="t('settings.backups.PolicyFailed')" />
      <btn variant="text" @click="loadPolicy()" v-text="t('settings.Retry')" />
    </p>
    <template v-else>
      <toggle :model-value="pForm.enabled" :label="t('settings.backups.Scheduled')" :hint="t('settings.backups.ScheduledHint')" @update:model-value="setP('enabled', $event)" />

      <div class="bk-grid">
        <dropdown :model-value="pForm.preset" :options="presetChoices" :label="t('settings.backups.Schedule')" @update:model-value="setP('preset', $event)" />
        <dropdown v-if="pForm.preset === 'weekly'" :model-value="pForm.weekday" :options="weekdays" :label="t('settings.backups.Weekday')" @update:model-value="setP('weekday', Number($event))" />
        <text-field v-if="pForm.preset === 'daily' || pForm.preset === 'weekly'" type="time" :model-value="pForm.time" :label="t('settings.backups.Time')" :error="pErr('schedule')" @update:model-value="setP('time', $event)" />
        <text-field v-if="pForm.preset === 'custom'" :model-value="pForm.cron" :label="t('settings.backups.Cron')" :hint="t('settings.backups.CronHint')" :error="pErr('schedule')" @update:model-value="setP('cron', $event)" />
        <text-field v-if="pForm.preset !== 'hourly' && pForm.preset !== 'every6h'" :model-value="pForm.timezone" :label="t('settings.backups.Timezone')" :hint="t('settings.backups.TimezoneHint')" @update:model-value="setP('timezone', $event.trim())" />
      </div>

      <div class="bk-grid bk-grid-pair">
        <text-field type="number" :model-value="pForm.keepLast" :label="t('settings.backups.KeepLast')" :hint="t('settings.backups.ZeroUnlimited')" :error="pErr('keepLast')" @update:model-value="setP('keepLast', $event === '' ? '' : Number($event))" />
        <text-field type="number" :model-value="pForm.maxAgeDays" :label="t('settings.backups.MaxAge')" :hint="t('settings.backups.ZeroUnlimited')" :error="pErr('maxAgeDays')" @update:model-value="setP('maxAgeDays', $event === '' ? '' : Number($event))" />
      </div>
      <dropdown :model-value="pForm.targetId === null ? '' : pForm.targetId" :options="policyTargets" :label="t('settings.backups.Target')" :hint="t('settings.backups.TargetHint')" @update:model-value="setP('targetId', $event === '' || $event === null ? null : Number($event))" />

      <div class="settings-subsection">
        <div class="bk-sub-head">
          <div>
            <h3 class="settings-subsection-title" v-text="t('settings.backups.Recent')" />
            <p class="settings-subsection-description" v-text="t('settings.backups.RecentHint')" />
          </div>
          <btn :disabled="running || hasRunningJob(jobs)" @click="runNow()"><icon name="backup" />{{ t('settings.backups.RunNow') }}</btn>
        </div>
        <p v-if="jobs.length === 0" class="bk-none" v-text="t('settings.backups.NoJobs')" />
        <ul v-else class="bk-list">
          <li v-for="job in jobs" :key="job.id" class="bk-row">
            <span :class="['badge', 'badge-dot', jobStatusClass(job)]" v-text="t('settings.backups.status.' + job.status)" />
            <div class="bk-row-text">
              <span class="bk-row-meta truncate" v-text="jobMeta(job)" />
              <span v-if="job.status === 'failed' && job.error" class="bk-row-error truncate" :title="job.error" v-text="job.error" />
            </div>
            <btn v-if="job.downloadable" variant="icon" :tooltip="t('settings.backups.Download')" :aria-label="t('settings.backups.Download')" @click="download(job)"><icon name="download" /></btn>
          </li>
        </ul>
      </div>
    </template>
  </settings-section>

  <overlay v-model="editing" :title="editTarget ? t('settings.backups.EditTargetTitle') : t('settings.backups.AddTarget')" closable class="bk-dialog">
    <form @submit.prevent="saveTarget()">
      <text-field :model-value="tForm.name" :label="t('settings.backups.Name')" :error="tErr('name')" autofocus @update:model-value="setT('name', $event)" />
      <dropdown v-if="!editTarget" :model-value="tForm.type" :options="typeChoices" :label="t('settings.backups.Type')" @update:model-value="setT('type', $event)" />
      <template v-if="tForm.type === 'local'">
        <text-field :model-value="tForm.path" :label="t('settings.backups.Path')" :hint="t('settings.backups.PathHint')" :error="tErr('path')" @update:model-value="setT('path', $event)" />
      </template>
      <template v-else>
        <text-field :model-value="tForm.url" :label="t('settings.backups.Url')" :error="tErr('url')" @update:model-value="setT('url', $event)" />
        <text-field :model-value="tForm.username" :label="t('settings.backups.Username')" @update:model-value="setT('username', $event)" />
        <secret-field v-model="tPassword" :label="t('settings.backups.Password')" :has-value="!!editTarget && tForm.hasPassword" />
        <text-field :model-value="tForm.basePath" :label="t('settings.backups.BasePath')" :hint="t('settings.backups.BasePathHint')" :error="tErr('basePath')" @update:model-value="setT('basePath', $event)" />
        <toggle :model-value="tForm.insecureSkipVerify" :label="t('settings.backups.SkipVerify')" :hint="t('settings.backups.SkipVerifyHint')" @update:model-value="setT('insecureSkipVerify', $event)" />
      </template>
      <toggle :model-value="tForm.verifyChecksum" :label="t('settings.backups.VerifyChecksum')" :hint="t('settings.backups.VerifyChecksumHint')" @update:model-value="setT('verifyChecksum', $event)" />

      <div class="bk-test" role="status">
        <btn :disabled="tTesting" @click="testTarget()"><icon name="settings-connection" />{{ tTesting ? t('settings.backups.Testing') : t('settings.backups.Test') }}</btn>
        <template v-if="tTest">
          <span v-if="tTest.ok" class="badge badge-dot badge-success" v-text="t('settings.backups.TestOk')" />
          <span v-else class="badge badge-dot badge-error" v-text="t('settings.backups.TestBad')" />
          <span v-if="!tTest.ok && tTest.error" class="bk-test-error truncate" :title="tTest.error" v-text="tTest.error" />
        </template>
      </div>
      <p v-if="tServerError" class="bk-server-error" v-text="tServerError" />

      <div class="form-actions bk-dialog-actions">
        <btn v-if="editTarget" variant="text" color="error" class="bk-delete" @click="deleteTarget()" v-text="t('settings.backups.Delete')" />
        <span class="spacer" />
        <btn @click="editing = false" v-text="t('common.Cancel')" />
        <btn color="primary" :disabled="tSaving" @click="saveTarget()"><icon name="save" />{{ t('settings.backups.SaveTarget') }}</btn>
      </div>
    </form>
  </overlay>
</template>
