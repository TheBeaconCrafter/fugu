<script setup>
import { ref, inject, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { elapsed, eventKey, formatDuration, isRunActive, statusTone, triggerParts } from '@/utils/automations'

// Run history table, either of one automation (automationId) or of all
// visible automations. Refreshes itself while a run on the page is active.
const props = defineProps({
  automationId: { type: [Number, String], default: () => null },
  limit: { type: Number, default: () => 20 },
  // bump to reload from outside (e.g. after "Run now")
  refreshKey: { type: Number, default: () => 0 }
})

const { t, te, locale } = useI18n()
const api = inject('api')

const runs = ref(null)
const failed = ref(false)
const page = ref(1)
const total = ref(0)
const status = ref('')
let timer = null
let unmounted = false

const STATUSES = ['', 'running', 'succeeded', 'failed', 'cancelled']

async function load() {
  try {
    const res = props.automationId
      ? await api.automation.listRuns(props.automationId, page.value, props.limit, status.value || undefined)
      : await api.automation.listAllRuns(page.value, props.limit, status.value || undefined)
    runs.value = (res && res.runs) || []
    total.value = (res && res.paging && res.paging.total) || 0
    failed.value = false
  } catch {
    failed.value = true
    if (runs.value === null) runs.value = []
  }
  schedule()
}

function schedule() {
  clearTimeout(timer)
  if (unmounted) return
  if ((runs.value || []).some(r => isRunActive(r.status))) timer = setTimeout(load, 3000)
}

watch(() => props.refreshKey, () => load())
watch(status, () => { page.value = 1; load() })
onMounted(load)
onUnmounted(() => {
  unmounted = true
  clearTimeout(timer)
})

function go(delta) {
  page.value += delta
  load()
}

function triggerText(run) {
  const p = triggerParts(run.trigger)
  if (p.key === 'event') {
    const k = 'automations.events.' + eventKey(p.event)
    return t('automations.trigger.eventNamed', { event: te(k) ? t(k) : p.event })
  }
  if (p.key === 'other') return p.value
  return t('automations.trigger.' + p.key)
}

function duration(run) {
  return formatDuration(elapsed(run.startedAt, run.finishedAt))
}
</script>

<template>
  <section class="card table-card run-list">
    <div class="card-header run-list-header">
      <h2 class="card-title" v-text="t('automations.RunHistory')" />
      <label class="select-input select-sm">
        <span class="sr-only" v-text="t('automations.FilterStatus')" />
        <select v-model="status">
          <option v-for="s in STATUSES" :key="s" :value="s" v-text="s ? t('automations.status.' + s) : t('automations.AllStatuses')" />
        </select>
      </label>
    </div>
    <table v-if="runs === null" class="data-table run-table" aria-busy="true">
      <tbody>
        <tr v-for="i in 3" :key="i">
          <td><span class="skeleton" style="width: 5rem" /></td>
          <td><span class="skeleton" style="width: 40%" /></td>
          <td class="hide-sm"><span class="skeleton" style="width: 6rem" /></td>
        </tr>
      </tbody>
    </table>
    <div v-else-if="failed && runs.length === 0" class="inline-empty">
      <icon name="offline-alert" />
      <span v-text="t('automations.RunsLoadFailed')" />
      <btn variant="text" @click="load()"><icon name="reload" />{{ t('automations.Retry') }}</btn>
    </div>
    <div v-else-if="runs.length === 0" class="inline-empty">
      <icon name="history" />
      <span v-text="status ? t('automations.NoRunsFiltered') : t('automations.NoRuns')" />
    </div>
    <table v-else class="data-table run-table">
      <thead>
        <tr>
          <th scope="col" v-text="t('automations.Status')" />
          <th v-if="!automationId" scope="col" v-text="t('automations.Automation')" />
          <th scope="col" :class="automationId ? '' : 'hide-sm'" v-text="t('automations.Trigger')" />
          <th scope="col" class="hide-sm" v-text="t('automations.Started')" />
          <th scope="col" class="num hide-sm" v-text="t('automations.Duration')" />
          <th scope="col" class="chevron-col"><span class="sr-only" v-text="t('automations.OpenRun')" /></th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="run in runs" :key="run.id" class="run-row">
          <td class="status-cell">
            <router-link class="stretched-link run-link" :to="{ name: 'AutomationRun', params: { runId: run.id } }">
              <span :class="['badge', 'badge-dot', statusTone(run.status) ? 'badge-' + statusTone(run.status) : '', isRunActive(run.status) ? 'is-live' : '']" v-text="t('automations.status.' + run.status)" />
            </router-link>
          </td>
          <td v-if="!automationId" class="name-cell">
            <span class="run-automation truncate" :title="run.automationName" v-text="run.automationName" />
            <span class="run-sub truncate show-sm-block">{{ triggerText(run) }} · {{ formatRelativeTime(run.createdAt, locale) }}</span>
          </td>
          <td :class="automationId ? 'name-cell' : 'hide-sm'">
            <span class="truncate" v-text="triggerText(run)" />
            <span v-if="automationId" class="run-sub truncate show-sm-block" v-text="formatRelativeTime(run.createdAt, locale)" />
          </td>
          <td class="hide-sm nowrap" :title="formatDateTime(run.startedAt || run.createdAt, locale)" v-text="formatRelativeTime(run.startedAt || run.createdAt, locale)" />
          <td class="num hide-sm" v-text="duration(run) || '-'" />
          <td class="chevron-col"><icon name="chevron-right" /></td>
        </tr>
      </tbody>
    </table>
    <div v-if="total > limit" class="pager">
      <span class="pager-range">{{ t('automations.PageRange', { from: (page - 1) * limit + 1, to: Math.min(page * limit, total), total }) }}</span>
      <btn variant="icon" :disabled="page <= 1" :aria-label="t('common.Back')" @click="go(-1)"><icon name="chevron-left" /></btn>
      <btn variant="icon" :disabled="page * limit >= total" :aria-label="t('common.Next')" @click="go(1)"><icon name="chevron-right" /></btn>
    </div>
  </section>
</template>
