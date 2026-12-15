<script setup>
import { ref, inject, onMounted, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const { t, locale } = useI18n()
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

onMounted(loadBackups)

async function loadBackups() {
  backups.value = (await props.server.getBackups()) || []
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
  <section class="card backup-manager">
    <div class="card-header">
      <div>
        <h2 class="card-title" v-text="t('backup.Backup')" />
        <p class="card-subtitle" v-text="t('backup.Description')" />
      </div>
    </div>
    <form v-if="server.hasScope('server.backup.create')" class="inline-form" @submit.prevent="save()">
      <text-field v-model="backupName" :label="t('backup.Name')" />
      <btn color="primary" :disabled="backupRunning || isLoading" @click="save()">
        <icon :name="backupRunning ? 'loading' : 'plus'" :spin="backupRunning" />{{ t('backup.Create') }}
      </btn>
    </form>

    <h3 class="section-title" v-text="t('backup.BackupsHeader')" />
    <ul v-if="backups === null" class="item-list" aria-busy="true">
      <li v-for="i in 3" :key="i" class="item-row"><span class="skeleton" style="width: 50%" /></li>
    </ul>
    <div v-else-if="sortedBackups.length === 0" class="empty-state">
      <icon name="backup" />
      <p v-text="t('backup.NoBackups')" />
    </div>
    <ul v-else :class="['item-list', 'backup-list', loading ? 'is-busy' : '']">
      <li v-for="backup in sortedBackups" :key="backup.id" class="item-row backup">
        <span class="item-icon"><icon name="backup" /></span>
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
</template>
