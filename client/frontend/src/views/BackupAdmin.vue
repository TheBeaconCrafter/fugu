<script setup>
import { ref, computed, inject, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import JobTable from '@/components/backup/JobTable.vue'
import ScheduleFields from '@/components/backup/ScheduleFields.vue'
import TargetDialog from '@/components/backup/TargetDialog.vue'
import { loadAllServers } from '@/components/automation/lookups'
import { scheduleError, scheduleForm, targetLocation } from '@/utils/backups'
import { apiError } from '@/utils/automations'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// Admin page for Fugu backups: targets (local, WebDAV), panel backups and the
// job history of every backup. See docs/features/backups.md.
const { t, te, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const route = useRoute()
const router = useRouter()

const canTargets = computed(() => api.auth.hasScope('backups.targets.view'))
const canEditTargets = computed(() => api.auth.hasScope('backups.targets.edit'))
const canPanel = computed(() => api.auth.hasScope('backups.panel'))
const tabs = computed(() => [canTargets.value ? 'targets' : null, canPanel.value ? 'panel' : null, canPanel.value ? 'jobs' : null].filter(Boolean))
const tab = ref(tabs.value.indexOf(route.query.tab) !== -1 ? route.query.tab : tabs.value[0])

function setTab(v) {
  tab.value = v
  router.replace({ query: v === tabs.value[0] ? {} : { tab: v } })
}

// --- targets ---------------------------------------------------------------
const targets = ref(null)
const types = ref([])
const targetOpen = ref(false)
const editing = ref(null)
const testing = ref({})
const testResults = ref({})

async function loadTargets() {
  try {
    const [list, ty] = await Promise.all([api.backup.getTargets(), types.value.length ? types.value : api.backup.getTargetTypes()])
    targets.value = list || []
    types.value = ty || []
  } catch {
    if (targets.value === null) targets.value = []
  }
}

function openTarget(tg) {
  editing.value = tg
  targetOpen.value = true
}

async function testTarget(tg) {
  testing.value[tg.id] = true
  try {
    testResults.value[tg.id] = await api.backup.testTarget(tg.id)
  } catch (e) {
    testResults.value[tg.id] = { ok: false, error: apiError(e).msg }
  } finally {
    testing.value[tg.id] = false
  }
}

function deleteTarget(tg) {
  events.emit(
    'confirm',
    { title: t('backups.DeleteTargetTitle', { name: tg.name }), body: t('backups.DeleteTargetBody') },
    {
      text: t('backups.DeleteTarget'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.backup.deleteTarget(tg.id)
        toast.success(t('backups.TargetDeleted'))
        loadTargets()
      }
    },
    { color: 'neutral' }
  )
}

function typeLabel(type) {
  const k = 'backups.targetTypes.' + type
  return te(k) ? t(k) : type
}

// --- panel backups ---------------------------------------------------------
const panelPolicy = ref(null)
const panelSaved = ref('')
const panelSaving = ref(false)
const panelJobs = ref(null)
const runningPanel = ref(false)
const panelDirty = computed(() => panelPolicy.value && JSON.stringify(panelBody()) !== panelSaved.value)
const panelBusy = computed(() => (panelJobs.value || []).some(j => j.status === 'running'))
let panelTimer = null
let unmounted = false

function panelBody() {
  const p = panelPolicy.value
  return {
    enabled: !!p.enabled,
    schedule: p.schedule || '',
    intervalMinutes: Number(p.intervalMinutes) || 0,
    timezone: (p.timezone || '').trim(),
    keepLast: Number(p.keepLast) || 0,
    maxAgeDays: Number(p.maxAgeDays) || 0,
    targetId: p.targetId ? Number(p.targetId) : null
  }
}

async function loadPanel() {
  try {
    panelPolicy.value = await api.backup.getPanelPolicy()
    panelSaved.value = JSON.stringify(panelBody())
  } catch { /* error toast from the api client */ }
  if (targets.value === null && canTargets.value) loadTargets()
  loadPanelJobs()
}

async function loadPanelJobs() {
  clearTimeout(panelTimer)
  if (unmounted) return
  try {
    const res = await api.backup.getJobs({ kind: 'panel-backup', limit: 10 })
    if (unmounted) return
    panelJobs.value = (res && res.jobs) || []
  } catch {
    if (panelJobs.value === null) panelJobs.value = []
  }
  if (panelBusy.value) panelTimer = setTimeout(loadPanelJobs, 3000)
}

async function savePanel() {
  if (scheduleError(scheduleForm(panelPolicy.value))) return
  panelSaving.value = true
  try {
    const res = await api.backup.updatePanelPolicy(panelBody())
    panelPolicy.value = { ...panelPolicy.value, ...res }
    panelSaved.value = JSON.stringify(panelBody())
    toast.success(t('backups.PolicySaved'))
  } finally {
    panelSaving.value = false
  }
}

async function runPanel() {
  runningPanel.value = true
  try {
    await api.backup.runPanelBackup()
    toast.success(t('backups.PanelBackupStarted'))
    await loadPanelJobs()
  } finally {
    runningPanel.value = false
  }
}

function download(job) {
  window.open(api.backup.getPanelBackupUrl(job.id), '_blank', 'noopener')
}

// --- all jobs --------------------------------------------------------------
const jobs = ref(null)
const jobKind = ref('')
const jobStatus = ref('')
const jobPage = ref(1)
const jobTotal = ref(0)
const serverNames = ref({})
const JOB_LIMIT = 20
let jobsTimer = null

async function loadJobs() {
  clearTimeout(jobsTimer)
  if (unmounted) return
  try {
    const filters = { page: jobPage.value, limit: JOB_LIMIT }
    if (jobKind.value) filters.kind = jobKind.value
    if (jobStatus.value) filters.status = jobStatus.value
    const res = await api.backup.getJobs(filters)
    if (unmounted) return
    jobs.value = (res && res.jobs) || []
    jobTotal.value = (res && res.paging && res.paging.total) || 0
  } catch {
    if (jobs.value === null) jobs.value = []
  }
  if ((jobs.value || []).some(j => j.status === 'running')) jobsTimer = setTimeout(loadJobs, 3000)
}

watch([jobKind, jobStatus], () => { jobPage.value = 1; loadJobs() })

function jobPageGo(delta) {
  jobPage.value += delta
  loadJobs()
}

const loaded = new Set()
function ensure(v) {
  if (loaded.has(v)) return
  loaded.add(v)
  if (v === 'targets') loadTargets()
  if (v === 'panel') loadPanel()
  if (v === 'jobs') {
    loadJobs()
    loadAllServers(api).then(list => { serverNames.value = Object.fromEntries(list.map(s => [s.id, s.name])) }).catch(() => {})
  }
}

watch(tab, v => ensure(v))
onMounted(() => { if (tab.value) ensure(tab.value) })
onUnmounted(() => {
  unmounted = true
  clearTimeout(panelTimer)
  clearTimeout(jobsTimer)
})
</script>

<template>
  <div class="page backup-admin-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('backups.Backups')" />
        <p class="page-description" v-text="t('backups.AdminDescription')" />
      </div>
      <div class="page-actions">
        <btn v-if="tab === 'targets' && canEditTargets" color="primary" @click="openTarget(null)"><icon name="plus" />{{ t('backups.AddTarget') }}</btn>
        <btn v-else-if="tab === 'panel' && canPanel" color="primary" :disabled="runningPanel || panelBusy" @click="runPanel()"><icon :name="runningPanel || panelBusy ? 'loading' : 'play'" :spin="runningPanel || panelBusy" />{{ t('backups.BackUpPanelNow') }}</btn>
      </div>
    </div>

    <div v-if="tabs.length > 1" class="list-toolbar">
      <div class="segmented" role="tablist">
        <button v-for="v in tabs" :key="v" type="button" role="tab" :aria-selected="tab === v" :class="['segment', tab === v ? 'active' : '']" @click="setTab(v)" v-text="t('backups.tabs.' + v)" />
      </div>
    </div>

    <!-- targets -->
    <template v-if="tab === 'targets'">
      <div v-if="targets === null" class="card table-card" aria-busy="true">
        <table class="data-table"><tbody><tr v-for="i in 2" :key="i"><td><span class="skeleton" style="width: 40%" /></td><td><span class="skeleton" style="width: 4rem" /></td></tr></tbody></table>
      </div>
      <div v-else-if="targets.length === 0" class="card empty-state">
        <icon name="backup" />
        <h2 class="empty-title" v-text="t('backups.NoTargets')" />
        <p class="text-muted" v-text="t('backups.NoTargetsHint')" />
        <btn v-if="canEditTargets" color="primary" @click="openTarget(null)"><icon name="plus" />{{ t('backups.AddTarget') }}</btn>
      </div>
      <div v-else class="card table-card">
        <table class="data-table target-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('common.Name')" />
              <th scope="col" class="hide-sm" v-text="t('backups.TargetType')" />
              <th scope="col" class="hide-md" v-text="t('backups.Connection')" />
              <th scope="col" class="actions-col"><span class="sr-only" v-text="t('backups.Actions')" /></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="tg in targets" :key="tg.id" class="target-row">
              <td class="name-cell">
                <span class="target-name truncate" :title="tg.name" v-text="tg.name" />
                <span class="target-sub truncate" :title="targetLocation(tg)" v-text="targetLocation(tg)" />
              </td>
              <td class="hide-sm type-cell">
                <span class="type-line">{{ typeLabel(tg.type) }}<template v-if="tg.hasPassword"> · {{ t('backups.PasswordSet') }}</template><template v-if="tg.verifyChecksum"> · {{ t('backups.Checksums') }}</template></span>
              </td>
              <td class="hide-md test-cell">
                <span v-if="testing[tg.id]" class="badge badge-dot is-live" v-text="t('backups.Testing')" />
                <span v-else-if="testResults[tg.id] && testResults[tg.id].ok" class="badge badge-dot badge-success" v-text="t('backups.Reachable')" />
                <span v-else-if="testResults[tg.id]" class="badge badge-dot badge-error" :title="testResults[tg.id].error" v-text="t('backups.TestFailedShort')" />
                <span v-else class="text-subtle" v-text="t('backups.NotTested')" />
                <span v-if="testResults[tg.id] && !testResults[tg.id].ok && testResults[tg.id].error" class="test-error truncate" :title="testResults[tg.id].error" v-text="testResults[tg.id].error" />
              </td>
              <td class="actions-col">
                <div class="row-actions">
                  <btn v-if="canEditTargets" variant="icon" :disabled="!!testing[tg.id]" :tooltip="t('backups.TestConnection')" :aria-label="t('backups.TestConnection')" @click="testTarget(tg)"><icon name="connection" /></btn>
                  <btn v-if="canEditTargets" variant="icon" :tooltip="t('backups.EditTarget')" :aria-label="t('backups.EditTarget')" @click="openTarget(tg)"><icon name="edit" /></btn>
                  <btn v-if="canEditTargets" variant="icon" class="danger" :tooltip="t('backups.DeleteTarget')" :aria-label="t('backups.DeleteTarget')" @click="deleteTarget(tg)"><icon name="remove" /></btn>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>

    <!-- panel backups -->
    <div v-else-if="tab === 'panel'" class="backup-columns">
      <section class="card panel-policy">
        <div class="card-header">
          <div>
            <h2 class="card-title" v-text="t('backups.PanelSchedule')" />
            <p class="card-subtitle" v-text="t('backups.PanelScheduleHint')" />
          </div>
        </div>
        <div v-if="!panelPolicy" class="stack" aria-busy="true"><span v-for="i in 3" :key="i" class="skeleton" style="height: 2.25rem" /></div>
        <form v-else class="backup-policy-form" @submit.prevent="savePanel()">
          <label class="switch-wrapper">
            <input v-model="panelPolicy.enabled" type="checkbox" />
            <span class="switch" />
            <div class="label" v-text="t('backups.ScheduleEnabled')" />
            <div v-if="panelPolicy.enabled && panelPolicy.nextRunAt" class="hint" :title="formatDateTime(panelPolicy.nextRunAt, locale)">{{ t('backups.NextRun', { when: formatRelativeTime(panelPolicy.nextRunAt, locale) }) }}</div>
          </label>
          <template v-if="panelPolicy.enabled">
            <schedule-fields :policy="panelPolicy" />
            <label class="mini-field">
              <span class="mini-label" v-text="t('backups.Target')" />
              <span class="select-input">
                <select v-model="panelPolicy.targetId">
                  <option :value="null" v-text="t('backups.PanelFolder')" />
                  <option v-for="tg in targets || []" :key="tg.id" :value="tg.id" v-text="tg.name" />
                </select>
              </span>
            </label>
          </template>
          <p class="mini-hint" v-text="t('backups.PanelContentsHint')" />
          <div class="form-actions">
            <btn color="primary" :disabled="panelSaving || !panelDirty" @click="savePanel()"><icon :name="panelSaving ? 'loading' : 'save'" :spin="panelSaving" />{{ t('backups.SaveSchedule') }}</btn>
          </div>
        </form>
      </section>
      <section class="card table-card">
        <div class="card-header job-header"><h2 class="card-title" v-text="t('backups.PanelBackups')" /></div>
        <job-table :jobs="panelJobs" can-download :empty-text="t('backups.NoPanelBackups')" @download="download" />
      </section>
    </div>

    <!-- all jobs -->
    <section v-else-if="tab === 'jobs'" class="card table-card">
      <div class="card-header job-header">
        <h2 class="card-title" v-text="t('backups.AllJobs')" />
        <div class="job-filters">
          <label class="select-input select-sm">
            <span class="sr-only" v-text="t('backups.FilterKind')" />
            <select v-model="jobKind">
              <option value="" v-text="t('backups.AllKinds')" />
              <option v-for="k in ['server-backup', 'server-restore', 'panel-backup']" :key="k" :value="k" v-text="t('backups.kind.' + k)" />
            </select>
          </label>
          <label class="select-input select-sm">
            <span class="sr-only" v-text="t('backups.FilterStatus')" />
            <select v-model="jobStatus">
              <option value="" v-text="t('automations.AllStatuses')" />
              <option v-for="s in ['running', 'success', 'failed']" :key="s" :value="s" v-text="t('backups.status.' + s)" />
            </select>
          </label>
        </div>
      </div>
      <job-table :jobs="jobs" show-server :server-names="serverNames" can-download @download="download" />
      <div v-if="jobTotal > JOB_LIMIT" class="pager">
        <span class="pager-range">{{ t('automations.PageRange', { from: (jobPage - 1) * JOB_LIMIT + 1, to: Math.min(jobPage * JOB_LIMIT, jobTotal), total: jobTotal }) }}</span>
        <btn variant="icon" :disabled="jobPage <= 1" :aria-label="t('common.Back')" @click="jobPageGo(-1)"><icon name="chevron-left" /></btn>
        <btn variant="icon" :disabled="jobPage * JOB_LIMIT >= jobTotal" :aria-label="t('common.Next')" @click="jobPageGo(1)"><icon name="chevron-right" /></btn>
      </div>
    </section>

    <target-dialog v-model="targetOpen" :target="editing" :types="types" @saved="loadTargets()" />
  </div>
</template>
