<script setup>
import { ref, computed, inject, onMounted, onUnmounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import GameBanner from '@/components/server/GameBanner.vue'
import { loadAllServers, loadSchema } from '@/components/automation/lookups'
import { eventText } from '@/components/automation/text'
import { countTargets, elapsed, findStepType, formatDuration, isRunActive, statusIcon, statusTone, triggerParts } from '@/utils/automations'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const { t, te, locale } = useI18n()
const api = inject('api')
const events = inject('events')
const toast = inject('toast')
const pageTitle = inject('pageTitle', null)
const route = useRoute()

const run = ref(null)
const notFound = ref(false)
const schema = ref(null)
const servers = ref({})
const open = ref({})
const now = ref(Date.now())
const cancelling = ref(false)
let pollTimer = null
let unmounted = false
let clock = null

const active = computed(() => run.value && isRunActive(run.value.status))
const counts = computed(() => countTargets(run.value))
const canRun = computed(() => api.auth.hasScope('automations.run'))

async function load() {
  clearTimeout(pollTimer)
  const runId = route.params.runId
  if (unmounted || !runId) return
  try {
    const r = await api.automation.getRun(runId)
    if (unmounted || runId !== route.params.runId) return
    run.value = r
    if (pageTitle) pageTitle.value = t('automations.RunOf', { name: run.value.automationName })
  } catch (e) {
    if (e && e.status === 404) { notFound.value = true; return }
  }
  if (run.value && isRunActive(run.value.status)) pollTimer = setTimeout(load, 1500)
}

watch(active, a => {
  clearInterval(clock)
  if (a) clock = setInterval(() => { now.value = Date.now() }, 1000)
}, { immediate: true })

watch(() => route.params.runId, (id, old) => {
  if (id && id !== old) { run.value = null; open.value = {}; load() }
})

onMounted(async () => {
  load()
  try { schema.value = await loadSchema(api) } catch { schema.value = { stepTypes: [] } }
  try {
    const list = await loadAllServers(api)
    servers.value = Object.fromEntries(list.map(s => [s.id, s]))
  } catch { /* banners fall back to the flat field */ }
})

onUnmounted(() => {
  unmounted = true
  clearTimeout(pollTimer)
  clearInterval(clock)
})

function serverOf(target) {
  return servers.value[target.serverId] || { id: target.serverId, name: target.serverName }
}

function stepTitle(step) {
  if (step.name) return step.name
  const st = findStepType(schema.value, step.type)
  return st ? st.name : step.type
}

function stepDuration(step) {
  return formatDuration(elapsed(step.startedAt, step.finishedAt, now.value))
}

function progress(target) {
  const done = target.steps.filter(s => ['pending', 'running'].indexOf(s.status) === -1).length
  return { done, total: target.steps.length }
}

function toggleLogs(target, step) {
  const key = target.serverId + ':' + step.index
  open.value[key] = !open.value[key]
}

function isOpen(target, step) {
  return !!open.value[target.serverId + ':' + step.index]
}

function triggerLabel() {
  const p = triggerParts(run.value.trigger)
  if (p.key === 'event') return t('automations.trigger.eventNamed', { event: eventText(t, te, p.event) })
  if (p.key === 'other') return p.value
  return t('automations.trigger.' + p.key)
}

function cancel() {
  events.emit(
    'confirm',
    { title: t('automations.CancelRunTitle'), body: t('automations.CancelRunBody') },
    {
      text: t('automations.CancelRun'),
      icon: 'cancel',
      color: 'error',
      action: async () => {
        cancelling.value = true
        try {
          await api.automation.cancelRun(run.value.id)
          toast.success(t('automations.RunCancelled'))
          await load()
        } finally {
          cancelling.value = false
        }
      }
    },
    { color: 'neutral', text: t('automations.KeepRunning') }
  )
}
</script>

<template>
  <div class="page automation-run-page">
    <router-link v-if="run" class="page-back" :to="{ name: 'AutomationView', params: { id: run.automationId } }"><icon name="back" />{{ run.automationName }}</router-link>
    <router-link v-else class="page-back" :to="{ name: 'AutomationList' }"><icon name="back" />{{ t('automations.Automations') }}</router-link>

    <div v-if="notFound" class="card inline-empty">
      <icon name="no-results" />
      <span v-text="t('automations.RunNotFound')" />
    </div>

    <template v-else>
      <div class="page-header">
        <div class="page-heading">
          <h1 class="page-title">
            <span v-if="run" v-text="t('automations.RunOf', { name: run.automationName })" />
            <span v-else class="skeleton" style="width: 16rem; height: 1.5rem; display: inline-block" />
          </h1>
          <div v-if="run" class="automation-meta">
            <span :class="['badge', 'badge-dot', statusTone(run.status) ? 'badge-' + statusTone(run.status) : '', active ? 'is-live' : '']" v-text="t('automations.status.' + run.status)" />
            <span class="meta-text truncate">
              {{ triggerLabel() }}
              · <span :title="formatDateTime(run.startedAt || run.createdAt, locale)">{{ formatRelativeTime(run.startedAt || run.createdAt, locale) }}</span>
              <template v-if="run.startedAt"> · <span class="tabular">{{ formatDuration(elapsed(run.startedAt, run.finishedAt, now)) }}</span></template>
            </span>
            <router-link v-if="run.parentRunId" class="meta-link" :to="{ name: 'AutomationRun', params: { runId: run.parentRunId } }" v-text="t('automations.ParentRun')" />
          </div>
        </div>
        <div v-if="run && active && canRun" class="page-actions">
          <btn color="error" :disabled="cancelling" @click="cancel()"><icon name="cancel" />{{ t('automations.CancelRun') }}</btn>
        </div>
      </div>

      <p v-if="run && run.error" class="run-error" role="alert"><icon name="offline-alert" /><span v-text="run.error" /></p>

      <div v-if="run && run.targets.length > 1" class="run-summary">
        <span v-for="(n, s) in counts" :key="s" class="run-summary-item">
          <span :class="['status-dot', 'tone-' + (statusTone(s) || 'neutral')]" />{{ t('automations.targetCount.' + s, { n }, n) }}
        </span>
      </div>

      <div v-if="!run" class="run-targets" aria-busy="true">
        <div v-for="i in 2" :key="i" class="server-tile run-target is-skeleton">
          <span class="skeleton" style="height: var(--banner-height); border-radius: 0" />
          <div class="run-steps"><div v-for="j in 4" :key="j" class="run-step"><span class="skeleton" style="width: 60%" /></div></div>
        </div>
      </div>
      <div v-else-if="run.targets.length === 0" class="card inline-empty">
        <icon name="history" />
        <span v-text="run.status === 'queued' ? t('automations.RunQueued') : t('automations.RunNoTargets')" />
      </div>
      <div v-else class="run-targets">
        <section v-for="target in run.targets" :key="target.serverId" :class="['server-tile', 'run-target', 'is-' + target.status]">
          <game-banner :server="serverOf(target)">
            <span :class="['badge', 'badge-dot', 'status-pill', 'banner-status', statusTone(target.status) ? 'badge-' + statusTone(target.status) : '']" v-text="t('automations.status.' + target.status)" />
            <div class="server-tile-title">
              <router-link v-if="servers[target.serverId]" class="server-tile-name" :to="{ name: 'ServerView', params: { id: target.serverId } }" :title="target.serverName" v-text="target.serverName || target.serverId" />
              <span v-else class="server-tile-name" :title="target.serverName" v-text="target.serverName || target.serverId" />
              <span class="server-tile-type" v-text="serverOf(target).type || target.serverId" />
            </div>
          </game-banner>
          <ol class="run-steps">
            <li v-for="step in target.steps" :key="step.index" :class="['run-step', 'is-' + step.status, step.continuedOnError ? 'is-continued' : '']">
              <button type="button" class="run-step-row" :aria-expanded="isOpen(target, step)" :disabled="!step.logs || step.logs.length === 0" @click="toggleLogs(target, step)">
                <icon :name="statusIcon(step.status, step.continuedOnError)" :spin="step.status === 'running'" :class="['run-step-icon', 'tone-' + (statusTone(step.status, step.continuedOnError) || 'neutral')]" />
                <span class="run-step-text">
                  <span class="run-step-title truncate" v-text="stepTitle(step)" />
                  <span v-if="step.error" class="run-step-error" v-text="step.error" />
                </span>
                <span class="run-step-time tabular" v-text="stepDuration(step)" />
                <icon v-if="step.logs && step.logs.length" :name="isOpen(target, step) ? 'collapse' : 'expand'" class="run-step-chevron" />
                <span class="sr-only" v-text="t('automations.status.' + step.status)" />
              </button>
              <pre v-if="isOpen(target, step)" class="run-step-logs">{{ step.logs.join('\n') }}</pre>
            </li>
          </ol>
          <div class="run-target-foot">
            <span class="tabular">{{ t('automations.StepsDone', progress(target)) }}</span>
            <div class="meter run-meter" role="meter" :aria-valuenow="progress(target).done" aria-valuemin="0" :aria-valuemax="progress(target).total" :style="{ '--value': (progress(target).total ? progress(target).done / progress(target).total * 100 : 0) + '%' }">
              <div class="meter-fill" />
            </div>
          </div>
        </section>
      </div>
    </template>
  </div>
</template>
