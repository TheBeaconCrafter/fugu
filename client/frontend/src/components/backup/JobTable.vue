<script setup>
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { formatDuration } from '@/utils/automations'
import { formatSize, jobTone } from '@/utils/backups'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// Backup job history rows (server backups, restores, panel backups).
const props = defineProps({
  jobs: { type: Array, default: () => null },
  showServer: { type: Boolean, default: () => false },
  serverNames: { type: Object, default: () => ({}) },
  canRestore: { type: Boolean, default: () => false },
  canDownload: { type: Boolean, default: () => false },
  busy: { type: Boolean, default: () => false },
  emptyText: { type: String, default: () => '' }
})
const emit = defineEmits(['restore', 'download'])

const { t, locale } = useI18n()

function what(job) {
  const kind = t('backups.kind.' + job.kind)
  if (props.showServer && job.serverId) return `${kind} · ${props.serverNames[job.serverId] || job.serverId}`
  return kind
}

function where(job) {
  if (job.targetName) return job.targetName
  return job.kind === 'panel-backup' ? t('backups.PanelFolder') : t('backups.NodeOnly')
}

function sub(job) {
  const parts = [t('backups.trigger.' + (job.trigger || 'manual'))]
  if (job.pruned) parts.push(t('backups.Pruned'))
  return parts.join(' · ')
}
</script>

<template>
  <table v-if="jobs === null" class="data-table job-table" aria-busy="true">
    <tbody>
      <tr v-for="i in 3" :key="i">
        <td><span class="skeleton" style="width: 5rem" /></td>
        <td><span class="skeleton" style="width: 50%" /></td>
        <td class="hide-sm"><span class="skeleton" style="width: 4rem" /></td>
      </tr>
    </tbody>
  </table>
  <div v-else-if="jobs.length === 0" class="inline-empty">
    <icon name="history" />
    <span v-text="emptyText || t('backups.NoJobs')" />
  </div>
  <table v-else :class="['data-table', 'job-table', busy ? 'is-busy' : '']">
    <thead>
      <tr>
        <th scope="col" v-text="t('backups.Status')" />
        <th scope="col" v-text="t('backups.Job')" />
        <th scope="col" class="hide-md" v-text="t('backups.Target')" />
        <th scope="col" class="num hide-sm" v-text="t('backups.Size')" />
        <th scope="col" class="hide-sm" v-text="t('backups.Started')" />
        <th scope="col" class="num hide-md" v-text="t('backups.Duration')" />
        <th scope="col" class="actions-col"><span class="sr-only" v-text="t('backups.Actions')" /></th>
      </tr>
    </thead>
    <tbody>
      <tr v-for="job in jobs" :key="job.id" :class="['job-row', 'is-' + job.status]">
        <td class="status-cell">
          <span :class="['badge', 'badge-dot', jobTone(job.status) ? 'badge-' + jobTone(job.status) : '', job.status === 'running' ? 'is-live' : '']" :title="job.error || ''" v-text="t('backups.status.' + job.status)" />
        </td>
        <td class="name-cell">
          <span class="job-what truncate" :title="what(job)" v-text="what(job)" />
          <span v-if="job.status === 'failed' && job.error" class="job-error" :title="job.error" v-text="job.error" />
          <span v-else-if="job.warnings && job.warnings.length" class="job-warning truncate" :title="job.warnings.join('\n')"><icon name="alert-outline" />{{ job.warnings[0] }}<template v-if="job.warnings.length > 1"> (+{{ job.warnings.length - 1 }})</template></span>
          <span v-else class="job-sub truncate">
            {{ sub(job) }}<span class="show-sm-inline"> · {{ formatRelativeTime(job.startedAt, locale) }}</span>
          </span>
        </td>
        <td class="hide-md target-cell"><span class="truncate" v-text="where(job)" /></td>
        <td class="num hide-sm" v-text="job.size ? formatSize(job.size) : '-'" />
        <td class="hide-sm nowrap" :title="formatDateTime(job.startedAt, locale)" v-text="formatRelativeTime(job.startedAt, locale)" />
        <td class="num hide-md" v-text="job.durationMs ? formatDuration(job.durationMs) : '-'" />
        <td class="actions-col">
          <div class="row-actions">
            <btn v-if="canRestore && job.restorable" variant="icon" :disabled="busy" :tooltip="t('backups.Restore')" :aria-label="t('backups.Restore')" @click="emit('restore', job)"><icon name="restore" /></btn>
            <btn v-if="canDownload && job.downloadable" variant="icon" :tooltip="t('backups.Download')" :aria-label="t('backups.Download')" @click="emit('download', job)"><icon name="download" /></btn>
          </div>
        </td>
      </tr>
    </tbody>
  </table>
</template>
