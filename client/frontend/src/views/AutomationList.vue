<script setup>
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import RunList from '@/components/automation/RunList.vue'
import RunDialog from '@/components/automation/RunDialog.vue'
import NewAutomationDialog from '@/components/automation/NewAutomationDialog.vue'
import ImportDialog from '@/components/automation/ImportDialog.vue'
import { downloadText, exportFileName } from '@/utils/automationTransfer'
import { targetsText, triggersText } from '@/components/automation/text'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { loadSchema } from '@/components/automation/lookups'
import { toEditorState, toInput } from '@/utils/automations'
import { normalizeQuery } from '@/utils/serverList'

const { t, te, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')
const route = useRoute()
const router = useRouter()

const automations = ref(null)
const failed = ref(false)
const query = ref('')
const view = ref(route.query.view === 'runs' ? 'runs' : 'list')
const newOpen = ref(false)
const runTarget = ref(null)
const runOpen = ref(false)
const toggling = ref({})
const importOpen = ref(false)
const exporting = ref(false)
let timer = null
let unmounted = false

const canEdit = computed(() => api.auth.hasScope('automations.edit'))
const canRun = computed(() => api.auth.hasScope('automations.run'))

const filtered = computed(() => {
  const q = normalizeQuery(query.value)
  const list = automations.value || []
  if (!q) return list
  return list.filter(a => [a.name, a.description].join(' ').toLowerCase().indexOf(q) !== -1)
})

async function load() {
  try {
    automations.value = (await api.automation.list()) || []
    failed.value = false
  } catch {
    failed.value = true
    if (automations.value === null) automations.value = []
  }
  clearTimeout(timer)
  if (unmounted) return
  // keep the "Running" chips honest while something runs
  if ((automations.value || []).some(a => a.running)) timer = setTimeout(load, 4000)
}

onMounted(load)
onUnmounted(() => {
  unmounted = true
  clearTimeout(timer)
})

function setView(v) {
  view.value = v
  router.replace({ query: v === 'runs' ? { view: 'runs' } : {} })
}

function openRun(a) {
  runTarget.value = a
  runOpen.value = true
}

// Export downloads the listed automations: the search result while searching, all of them otherwise.
async function exportList() {
  const list = query.value ? filtered.value : automations.value || []
  if (list.length === 0) return
  exporting.value = true
  try {
    const yaml = await api.automation.exportYaml(query.value ? list.map(a => a.id) : [])
    downloadText(yaml, exportFileName(list))
  } finally {
    exporting.value = false
  }
}

async function toggleEnabled(a) {
  toggling.value[a.id] = true
  try {
    const schema = await loadSchema(api)
    const state = toEditorState(a)
    state.enabled = !a.enabled
    const updated = await api.automation.update(a.id, toInput(state, schema))
    Object.assign(a, updated)
    toast.success(t(updated.enabled ? 'automations.Enabled' : 'automations.Disabled'))
  } finally {
    toggling.value[a.id] = false
  }
}
</script>

<template>
  <div class="page automation-list-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('automations.Automations')" />
      </div>
      <div class="page-actions">
        <btn v-if="automations && automations.length" variant="text" :disabled="exporting" :tooltip="t(query ? 'automations.ExportFilteredHint' : 'automations.ExportHint')" @click="exportList()">
          <icon :name="exporting ? 'loading' : 'download'" :spin="exporting" />{{ t('automations.Export') }}
        </btn>
        <btn v-if="canEdit" variant="text" @click="importOpen = true"><icon name="upload" />{{ t('automations.Import') }}</btn>
        <btn v-if="canEdit" v-hotkey="'c'" color="primary" @click="newOpen = true"><icon name="plus" />{{ t('automations.New') }}</btn>
      </div>
    </div>

    <div class="list-toolbar">
      <div class="segmented" role="tablist">
        <button type="button" role="tab" :aria-selected="view === 'list'" :class="['segment', view === 'list' ? 'active' : '']" @click="setView('list')">
          {{ t('automations.Automations') }}<span v-if="automations" class="segment-count" v-text="automations.length" />
        </button>
        <button type="button" role="tab" :aria-selected="view === 'runs'" :class="['segment', view === 'runs' ? 'active' : '']" @click="setView('runs')" v-text="t('automations.RunHistory')" />
      </div>
      <label v-if="view === 'list' && automations && automations.length > 5" class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('automations.Search')" />
        <input v-model="query" type="search" :placeholder="t('automations.Search')" @keydown.escape="query = ''" />
      </label>
    </div>

    <template v-if="view === 'list'">
      <div v-if="automations === null" class="card table-card" aria-busy="true">
        <table class="data-table automation-table">
          <tbody>
            <tr v-for="i in 3" :key="i">
              <td><span class="skeleton" style="width: 40%" /></td>
              <td class="hide-sm"><span class="skeleton" style="width: 8rem" /></td>
              <td><span class="skeleton" style="width: 4rem" /></td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else-if="failed && automations.length === 0" class="card inline-empty">
        <icon name="offline-alert" />
        <span v-text="t('automations.LoadFailed')" />
        <btn variant="text" @click="load()"><icon name="reload" />{{ t('automations.Retry') }}</btn>
      </div>
      <div v-else-if="automations.length === 0" class="card empty-state">
        <icon name="automation" />
        <h2 class="empty-title" v-text="t('automations.NoAutomations')" />
        <p class="text-muted" v-text="t('automations.NoAutomationsHint')" />
      </div>
      <div v-else-if="filtered.length === 0" class="card empty-state">
        <icon name="no-results" />
        <h2 class="empty-title" v-text="t('common.NoResults')" />
      </div>
      <div v-else class="card table-card">
        <table class="data-table automation-table">
          <thead>
            <tr>
              <th scope="col" v-text="t('common.Name')" />
              <th scope="col" class="hide-sm" v-text="t('automations.Trigger')" />
              <th scope="col" class="hide-md" v-text="t('automations.Targets')" />
              <th scope="col" v-text="t('automations.Status')" />
              <th scope="col" class="actions-col"><span class="sr-only" v-text="t('automations.Actions')" /></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="a in filtered" :key="a.id" class="automation-row">
              <td class="name-cell">
                <router-link class="automation-name stretched-link" :to="{ name: 'AutomationView', params: { id: a.id } }" :title="a.name" v-text="a.name" />
                <span class="automation-sub truncate hide-sm" :title="a.description" v-text="a.description || t('automations.StepCount', { n: a.steps.length }, a.steps.length)" />
                <span class="automation-sub truncate show-sm-block" v-text="triggersText(t, te, a.triggers)" />
              </td>
              <td class="hide-sm trigger-cell">
                <span class="truncate" v-text="triggersText(t, te, a.triggers)" />
                <span v-if="a.enabled && a.nextRunAt" class="automation-sub truncate" :title="formatDateTime(a.nextRunAt, locale)">{{ t('automations.NextRun', { when: formatRelativeTime(a.nextRunAt, locale) }) }}</span>
              </td>
              <td class="hide-md targets-cell"><span class="truncate" v-text="targetsText(t, a.targets)" /></td>
              <td class="status-cell">
                <div class="status-line">
                  <label v-if="canEdit" class="switch-wrapper switch-inline above-link" :title="t(a.enabled ? 'automations.Disable' : 'automations.Enable')">
                    <input type="checkbox" role="switch" :checked="a.enabled" :disabled="!!toggling[a.id]" @change="toggleEnabled(a)" />
                    <span :class="['switch', toggling[a.id] ? 'disabled' : '']" />
                    <span class="sr-only" v-text="t('automations.EnabledLabel', { name: a.name })" />
                  </label>
                  <span v-if="a.running" class="badge badge-dot badge-accent is-live" v-text="t('automations.status.running')" />
                  <span v-else-if="!canEdit && a.enabled" class="badge badge-dot badge-success" v-text="t('automations.On')" />
                  <span v-else-if="!canEdit" class="badge badge-dot" v-text="t('automations.Off')" />
                  <span v-else class="status-word" v-text="t(a.enabled ? 'automations.On' : 'automations.Off')" />
                </div>
              </td>
              <td class="actions-col">
                <div class="row-actions above-link">
                  <btn v-if="canRun" variant="icon" :tooltip="t('automations.RunNow')" :aria-label="t('automations.RunNow')" @click="openRun(a)"><icon name="play" /></btn>
                  <btn v-if="canEdit" variant="icon" class="hide-sm" :tooltip="t('automations.Edit')" :aria-label="t('automations.Edit')" @click="router.push({ name: 'AutomationEdit', params: { id: a.id } })"><icon name="edit" /></btn>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <run-list v-else />

    <new-automation-dialog v-model="newOpen" />
    <import-dialog v-if="canEdit" v-model="importOpen" @imported="load()" />
    <run-dialog v-model="runOpen" :automation="runTarget" @started="load()" />
  </div>
</template>
