<script setup>
import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import RunList from '@/components/automation/RunList.vue'
import RunDialog from '@/components/automation/RunDialog.vue'
import { loadSchema } from '@/components/automation/lookups'
import { stepSummaryText, targetsText, triggerText } from '@/components/automation/text'
import { findStepType, prettyGoDuration } from '@/utils/automations'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const { t, te, locale } = useI18n()
const api = inject('api')
const pageTitle = inject('pageTitle', null)
const route = useRoute()
const router = useRouter()

const automation = ref(null)
const schema = ref(null)
const others = ref([])
const runOpen = ref(false)
const refreshKey = ref(0)
let timer = null
let unmounted = false
const id = route.params.id

const canEdit = computed(() => api.auth.hasScope('automations.edit'))
const canRun = computed(() => api.auth.hasScope('automations.run'))

async function load() {
  if (unmounted) return
  const a = await api.automation.get(id)
  if (unmounted) return
  automation.value = a
  if (pageTitle) pageTitle.value = automation.value.name
  clearTimeout(timer)
  if (automation.value.running) timer = setTimeout(load, 4000)
}

onMounted(async () => {
  await load()
  try {
    schema.value = await loadSchema(api)
  } catch {
    schema.value = { stepTypes: [] }
  }
  if (automation.value.steps.some(s => s.type === 'runAutomation')) {
    try { others.value = await api.automation.list() } catch { others.value = [] }
  }
})
onUnmounted(() => {
  unmounted = true
  clearTimeout(timer)
})

function stepTitle(step) {
  if (step.name) return step.name
  const st = findStepType(schema.value, step.type)
  return st ? st.name : step.type
}

function onStarted() {
  refreshKey.value += 1
  load()
}
</script>

<template>
  <div class="page automation-page">
    <router-link class="page-back" :to="{ name: 'AutomationList' }"><icon name="back" />{{ t('automations.Automations') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title">
          <span v-if="automation" v-text="automation.name" />
          <span v-else class="skeleton" style="width: 14rem; height: 1.5rem; display: inline-block" />
        </h1>
        <div v-if="automation" class="automation-meta">
          <span v-if="automation.running" class="badge badge-dot badge-accent is-live" v-text="t('automations.status.running')" />
          <span v-else-if="automation.enabled" class="badge badge-dot badge-success" v-text="t('automations.On')" />
          <span v-else class="badge badge-dot" v-text="t('automations.Off')" />
          <span v-if="automation.description" class="truncate meta-text" :title="automation.description" v-text="automation.description" />
        </div>
      </div>
      <div v-if="automation" class="page-actions">
        <btn v-if="canEdit" color="neutral" @click="router.push({ name: 'AutomationEdit', params: { id: automation.id } })"><icon name="edit" />{{ t('automations.Edit') }}</btn>
        <btn v-if="canRun" color="primary" @click="runOpen = true"><icon name="play" />{{ t('automations.RunNow') }}</btn>
      </div>
    </div>

    <div class="automation-columns">
      <div class="automation-side">
        <section class="card">
          <div class="card-header"><h2 class="card-title" v-text="t('automations.Overview')" /></div>
          <dl v-if="automation" class="node-facts">
            <div class="kv">
              <dt v-text="t('automations.Triggers')" />
              <dd class="trigger-values">
                <span v-if="automation.triggers.length === 0" v-text="t('automations.trigger.manualOnly')" />
                <span v-for="(tr, i) in automation.triggers" :key="i" class="truncate" :title="tr.cron || tr.event">{{ triggerText(t, te, tr) }}<template v-if="tr.timezone"> ({{ tr.timezone }})</template></span>
              </dd>
            </div>
            <div v-if="automation.nextRunAt" class="kv">
              <dt v-text="t('automations.NextRunLabel')" />
              <dd :title="formatDateTime(automation.nextRunAt, locale)" v-text="formatRelativeTime(automation.nextRunAt, locale)" />
            </div>
            <div class="kv">
              <dt v-text="t('automations.Targets')" />
              <dd><span class="truncate" v-text="targetsText(t, automation.targets)" /></dd>
            </div>
            <div class="kv">
              <dt v-text="t('automations.TargetMode')" />
              <dd v-text="t('automations.mode.' + (automation.options.targetMode || 'sequential')) + (automation.options.targetMode === 'parallel' && automation.options.maxParallel ? ' · ' + t('automations.MaxParallelShort', { n: automation.options.maxParallel }) : '')" />
            </div>
            <div class="kv">
              <dt v-text="t('automations.Updated')" />
              <dd :title="formatDateTime(automation.updatedAt, locale)" v-text="formatRelativeTime(automation.updatedAt, locale)" />
            </div>
          </dl>
          <div v-else class="node-facts" aria-busy="true">
            <div v-for="i in 4" :key="i" class="kv"><span class="skeleton" style="width: 30%" /><span class="skeleton" style="width: 40%" /></div>
          </div>
        </section>

        <section class="card">
          <div class="card-header">
            <h2 class="card-title" v-text="t('automations.Steps')" />
            <span v-if="automation" class="card-count" v-text="automation.steps.length" />
          </div>
          <ol v-if="automation" class="step-outline">
            <li v-for="(step, i) in automation.steps" :key="i" class="step-outline-row">
              <icon :name="'step-' + (findStepType(schema, step.type) ? step.type : 'unknown')" />
              <span class="step-outline-text">
                <span class="step-outline-title truncate" v-text="stepTitle(step)" />
                <span v-if="stepTitle(step) !== stepSummaryText(t, te, step, others)" class="step-outline-sub truncate" v-text="stepSummaryText(t, te, step, others)" />
              </span>
              <span v-if="step.onError === 'continue'" class="step-outline-meta" v-text="t('automations.onError.continueShort')" />
              <span v-else-if="step.onError === 'abortRun'" class="step-outline-meta" v-text="t('automations.onError.abortRunShort')" />
              <span v-if="step.timeout" class="step-outline-meta" v-text="prettyGoDuration(step.timeout)" />
            </li>
          </ol>
        </section>
      </div>

      <run-list v-if="automation" :automation-id="automation.id" :refresh-key="refreshKey" />
    </div>

    <run-dialog v-model="runOpen" :automation="automation" @started="onStarted" />
  </div>
</template>
