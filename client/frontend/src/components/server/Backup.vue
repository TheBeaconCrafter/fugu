<script setup>
import { ref, inject, onMounted, onUnmounted, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import JobTable from '@/components/backup/JobTable.vue'
import RestoreDialog from '@/components/backup/RestoreDialog.vue'
import ServerBackupSchedule from '@/components/backup/ServerBackupSchedule.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { storageLabel } from '@/utils/backupLimits'

const { t, locale } = useI18n()
const api = inject('api')
const events = inject('events')
const toast = inject('toast')

const props = defineProps({
  server: { type: Object, required: true }
})

const backups = ref(null)
const backupName = ref('')
const backupRunning = ref(false)
const loading = ref(false)
const sortedBackups = computed(() => (backups.value || []).slice().sort((a, b) => b.createdAt.localeCompare(a.createdAt)))
const isLoading = computed(() => !Array.isArray(backups.value) || loading.value)

// Fugu scheduled backups (docs/features/backups.md); hidden when the panel
// does not offer them or the user lacks server.backup.view
const fugu = ref(false)
const capabilities = ref(null)
const jobs = ref(null)
const jobPage = ref(1)
const jobTotal = ref(0)
const JOB_LIMIT = 10
const startingJob = ref(false)
const restoreJob = ref(null)
const restoreOpen = ref(false)
const restoring = ref(false)
const canView = computed(() => props.server.hasScope('server.backup.view'))
const canCreate = computed(() => props.server.hasScope('server.backup.create'))
const canRestore = computed(() => props.server.hasScope('server.backup.restore'))
// the viewer's own backup limits on this server (docs/features/server-access.md)
const ownLimit = computed(() => {
  const n = props.server.maxBackups || 0
  const size = storageLabel(props.server.maxBackupStorageMb)
  if (n && size) return t('backup.YourLimitBoth', { n, size }, n)
  if (n) return t('backup.YourLimitCount', { n }, n)
  if (size) return t('backup.YourLimitStorage', { size })
  return ''
})
const canStop = computed(() => props.server.hasScope('server.stop') && props.server.hasScope('server.start'))
const jobRunning = computed(() => (jobs.value || []).some(j => j.status === 'running'))
let pollTimer = null
let unmounted = false

onMounted(async () => {
  loadBackups()
  if (!canView.value || !api.server.getBackupCapabilities) return
  try {
    capabilities.value = await api.server.getBackupCapabilities(props.server.id)
    fugu.value = true
  } catch {
    fugu.value = false
    return
  }
  loadJobs()
})

onUnmounted(() => {
  unmounted = true
  clearTimeout(pollTimer)
})

async function loadBackups() {
  backups.value = (await props.server.getBackups()) || []
}

async function loadJobs() {
  clearTimeout(pollTimer)
  if (unmounted) return
  const wasRunning = jobRunning.value
  try {
    const res = await api.server.getBackupJobs(props.server.id, { page: jobPage.value, limit: JOB_LIMIT })
    if (unmounted) return
    jobs.value = (res && res.jobs) || []
    jobTotal.value = (res && res.paging && res.paging.total) || 0
  } catch {
    if (jobs.value === null) jobs.value = []
  }
  if (wasRunning && !jobRunning.value) loadBackups()
  if (jobRunning.value) pollTimer = setTimeout(loadJobs, 3000)
}

function jobPageGo(delta) {
  jobPage.value += delta
  loadJobs()
}

async function runJob() {
  startingJob.value = true
  try {
    await api.server.runBackupJob(props.server.id)
    toast.success(t('backup.BackupStarted'))
    jobPage.value = 1
    await loadJobs()
  } finally {
    startingJob.value = false
  }
}

function askRestoreJob(job) {
  restoreJob.value = job
  restoreOpen.value = true
}

async function doRestoreJob({ stopServer }) {
  restoring.value = true
  try {
    await api.server.restoreBackupJob(props.server.id, restoreJob.value.id, { stopServer: canStop.value && stopServer })
    toast.success(t('backup.RestoreStarted'))
    restoreOpen.value = false
    jobPage.value = 1
    await loadJobs()
  } finally {
    restoring.value = false
  }
}

async function save() {
  try {
    backupRunning.value = true
    await props.server.createBackup(backupName.value)
    backupName.value = ''
    toast.success(t('backup.BackupStarted'))
    await loadBackups()
  } finally {
    backupRunning.value = false
  }
}

function promptRestore(backup) {
  events.emit(
    'confirm',
    { title: t('backup.RestorePrompt'), body: t('backup.RestorePromptBody') },
    { text: t('backup.Restore'), icon: 'restore', action: () => restore(backup) },
    { color: 'neutral' }
  )
}

async function restore(backup) {
  try {
    loading.value = true
    await props.server.restoreBackup(backup.id)
    toast.success(t('backup.RestoreStarted'))
    await loadBackups()
  } finally {
    loading.value = false
  }
}

function promptDelete(backup) {
  events.emit(
    'confirm',
    { title: t('backup.DeletePrompt'), body: t('backup.DeletePromptBody') },
    { text: t('backup.Delete'), icon: 'remove', color: 'error', action: () => deleteBackup(backup) },
    { color: 'primary' }
  )
}

async function deleteBackup(backup) {
  try {
    loading.value = true
    await props.server.deleteBackup(backup.id)
    toast.success(t('backup.Deleted'))
    await loadBackups()
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div :class="['server-backups', fugu ? 'has-schedule' : '']">
    <div class="server-backups-main">
      <section class="card backup-manager">
        <div class="card-header">
          <div>
            <h2 class="card-title" v-text="t('backup.BackupsHeader')" />
          </div>
        </div>
        <form v-if="server.hasScope('server.backup.create')" class="inline-form" @submit.prevent="save()">
          <text-field v-model="backupName" :label="t('backup.Name')" />
          <btn color="primary" :disabled="backupRunning || isLoading" @click="save()">
            <icon :name="backupRunning ? 'loading' : 'plus'" :spin="backupRunning" />{{ t('backup.Create') }}
          </btn>
        </form>
        <p v-if="ownLimit && canCreate" class="backup-limit text-subtle" v-text="ownLimit" />

        <ul v-if="backups === null" class="item-list" aria-busy="true">
          <li v-for="i in 3" :key="i" class="item-row"><span class="skeleton" style="width: 50%" /></li>
        </ul>
        <div v-else-if="sortedBackups.length === 0" class="empty-state">
          <icon name="backup" />
          <p v-text="t('backup.NoBackups')" />
        </div>
        <ul v-else :class="['item-list', 'backup-list', loading ? 'is-busy' : '']">
          <li v-for="backup in sortedBackups" :key="backup.id" class="item-row backup">
            <div class="item-text">
              <span class="item-title truncate" v-text="backup.name" />
              <span class="item-sub text-subtle" :title="formatDateTime(backup.createdAt, locale)" v-text="formatRelativeTime(backup.createdAt, locale)" />
            </div>
            <div class="item-actions">
              <btn v-if="server.hasScope('server.backup.restore')" variant="icon" :tooltip="t('backup.Restore')" :aria-label="t('backup.Restore')" :disabled="backupRunning || loading" @click="promptRestore(backup)"><icon name="restore" /></btn>
              <a class="button icon dl-link" :href="server.getBackupUrl(backup.id)" target="_blank" rel="noopener" :data-tooltip="t('backup.Download')" :aria-label="t('backup.Download')"><icon name="download" /></a>
              <btn v-if="server.hasScope('server.backup.delete')" variant="icon" class="danger" :tooltip="t('backup.Delete')" :aria-label="t('backup.Delete')" :disabled="backupRunning || loading" @click="promptDelete(backup)"><icon name="remove" /></btn>
            </div>
          </li>
        </ul>
      </section>

      <section v-if="fugu" class="card table-card backup-jobs">
        <div class="card-header job-header">
          <h2 class="card-title" v-text="t('backups.History')" />
          <btn v-if="canCreate" color="neutral" class="small-button" :disabled="startingJob || jobRunning" :tooltip="t('backups.RunJobHint')" @click="runJob()">
            <icon :name="startingJob || jobRunning ? 'loading' : 'play'" :spin="startingJob || jobRunning" />{{ t('backups.RunJob') }}
          </btn>
        </div>
        <job-table :jobs="jobs" :can-restore="canRestore" :busy="restoring" @restore="askRestoreJob" />
        <div v-if="jobTotal > JOB_LIMIT" class="pager">
          <span class="pager-range">{{ t('automations.PageRange', { from: (jobPage - 1) * JOB_LIMIT + 1, to: Math.min(jobPage * JOB_LIMIT, jobTotal), total: jobTotal }) }}</span>
          <btn variant="icon" :disabled="jobPage <= 1" :aria-label="t('common.Back')" @click="jobPageGo(-1)"><icon name="chevron-left" /></btn>
          <btn variant="icon" :disabled="jobPage * JOB_LIMIT >= jobTotal" :aria-label="t('common.Next')" @click="jobPageGo(1)"><icon name="chevron-right" /></btn>
        </div>
      </section>
    </div>

    <server-backup-schedule v-if="fugu" :server="server" :capabilities="capabilities" />

    <restore-dialog v-model="restoreOpen" :job="restoreJob" :can-stop="canStop" :busy="restoring" @confirm="doRestoreJob" />
  </div>
</template>
