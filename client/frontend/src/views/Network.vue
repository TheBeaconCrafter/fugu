<script setup>
import { computed, nextTick, ref, provide, inject, onUnmounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { featureFlags } from '@/plugins/featureFlags'
import { active, loadOverview, pollVisible } from '@/utils/network'
import BeaconLabs from './BeaconLabs.vue'
import PlanReview from '@/components/network/PlanReview.vue'
import JobProgress from '@/components/network/JobProgress.vue'
import Access from '@/components/network/Access.vue'
import Nodes from '@/components/network/Nodes.vue'
import Overview from '@/components/network/Overview.vue'
import Servers from '@/components/network/Servers.vue'
import Plugins from '@/components/network/Plugins.vue'
import SoftwareUpgrade from '@/components/network/SoftwareUpgrade.vue'
import CreateServer from '@/components/network/CreateServer.vue'
import Definitions from '@/components/network/Definitions.vue'
import Blueprints from '@/components/network/Blueprints.vue'
import { statusTone } from '@/utils/networkJobs'
import Btn from '@/components/ui/Btn.vue'

const api = inject('api'),
  net = api.network,
  has = (s) => api.auth.hasScope(s),
  edit = has('network.edit')
const { t } = useI18n(),
  l = (k) => t('network.' + k)
const route = useRoute(),
  page = computed(() => route.params.section || 'overview')
// the last overview and jobs show at once when the screen is opened again; both load anew right away
const overview = ref(net.cached('getOverview')),
  rows = computed(() => overview.value?.members || []),
  error = ref(''),
  jobs = ref(net.cached('getJobs', { limit: 50 }) || []),
  job = ref(),
  review = ref(),
  busy = ref(false)
const dismissed = ref(false)
watch(() => jobs.value.filter(active).map(j => j.id), (next, previous) => {
  if (next.some(id => !previous.includes(id))) dismissed.value = false
  // a finished job changed servers: the answers the pages kept are out of date
  if (previous.some(id => !next.includes(id))) net.forget()
})
const name = (id) => rows.value.find((r) => r.serverId === id)?.name || id
function fail(e) {
  error.value =
    e.status === 501
      ? l('unavailable')
      : e.code === 'ErrNetworkDisabled'
        ? l('disabled')
        : e.msg || e.message || l('failed')
}
async function run(fn) {
  error.value = ''
  try {
    return await fn()
  } catch (e) {
    fail(e)
  }
}
// servers hidden from the network screen (GET /excluded) and the pending
// "exclude" confirmation
const excluded = ref(net.cached('getExcluded') || []),
  excluding = ref(),
  excludeDialog = ref()
const loadExcluded = () =>
  run(async () => {
    excluded.value = (await net.getExcluded()) || []
  })
function exclude(server, done) {
  excluding.value = { serverId: server.serverId, name: server.name, done }
  nextTick(() => excludeDialog.value?.showModal())
}
async function confirmExclude() {
  const { serverId, done } = excluding.value
  excludeDialog.value.close()
  excluding.value = null
  await setExcluded(() => net.excludeServers([serverId]))
  done?.()
}
async function setExcluded(call) {
  busy.value = true
  await run(async () => {
    excluded.value = (await call()) || []
    await refresh()
  })
  busy.value = false
}
// the panel answers from a recent snapshot and says when a newer detection
// runs; follow it until it is current
let stopOverview
const refresh = () =>
  new Promise((resolve) => {
    stopOverview?.()
    error.value = ''
    let first = true
    const settle = () => {
      if (first) {
        first = false
        resolve()
      }
    }
    stopOverview = loadOverview(
      () => net.getOverview(),
      (o) => {
        overview.value = o
        settle()
      },
      (e) => {
        fail(e)
        settle()
      }
    )
  })
let stop
watch(
  () => featureFlags.network,
  (enabled) => {
    stop?.()
    if (!enabled) return
    refresh()
    loadExcluded()
    // the job list is not asked for while the page is hidden; it loads at once when the page is shown again
    stop = pollVisible(
      () => net.getJobs({ limit: 50 }),
      (data) => {
        jobs.value = data || []
        return true
      },
      fail,
      5000
    )
  },
  { immediate: true }
)
onUnmounted(() => {
  stop?.()
  stopOverview?.()
})
function openJob(id) {
  job.value = id
}
async function plan(action, data, changed = false) {
  if (busy.value) return
  const request = JSON.parse(JSON.stringify(data))
  busy.value = true
  await run(async () => {
    const result =
      action === 'declarative' ? await net.planDeclarative(request.yaml) : await net.plan(action, request)
    review.value = {
      action,
      request,
      plan: result.plan || result,
      changes: result.changes,
      warnings: result.plan && result.warnings,
      changed
    }
  })
  busy.value = false
}
function preview(title, data, save) {
  review.value = {
    action: title,
    plan: {
      steps: [
        {
          name: title,
          changes: [{ summary: title, after: typeof data === 'string' ? data : JSON.stringify(data, null, 2) }]
        }
      ]
    },
    save
  }
}
async function confirm() {
  if (busy.value) return
  const { action, request, plan: proposal, save } = review.value
  busy.value = true
  try {
    const result = save
      ? await save()
      : action === 'declarative'
        ? await net.applyDeclarative(request.yaml, proposal.hash)
        : await net.start(action, request, proposal.hash)
    review.value = null
    if (result?.id) openJob(result.id)
    else refresh()
  } catch (e) {
    review.value = null
    if (e.code === 'ErrNetworkPlanChanged' && !save) {
      busy.value = false
      await plan(action, request, true)
    } else fail(e)
  } finally {
    busy.value = false
  }
}
provide('network', {
  excluded,
  exclude,
  setExcluded,
  api,
  net,
  l,
  rows,
  name,
  overview,
  run,
  fail,
  edit,
  has,
  plan,
  preview,
  openJob,
  busy,
  refresh
})
</script>
<template>
  <div class="page network">
    <div v-if="page !== 'beaconlabs'" class="page-header">
      <div class="page-heading">
        <h1 class="page-title">{{ l(page === 'software' ? 'upgradeTitle' : page) }}</h1>
        <p v-if="featureFlags.network && page !== 'overview'" class="page-guide">{{ l('guide.' + page) }}</p>
      </div>
      <details v-if="jobs.some(active) && !dismissed" class="tray">
        <summary>{{ l('jobs') }} · {{ jobs.filter(active).length }}</summary>
        <div class="box">
          <button v-for="j in jobs.filter(active)" :key="j.id" class="link" @click="openJob(j.id)">
            {{ j.summary || j.action }} <progress :value="j.done" :max="j.total || 1" /> {{ j.done }} /
            {{ j.total }}
          </button>
          <button class="link" @click="dismissed = true">{{ l('dismiss') }}</button>
        </div>
      </details>
    </div>
    <p v-if="!featureFlags.network" class="box">{{ l('disabled') }}</p>
    <template v-else>
      <p v-if="error" role="status" class="box">
        {{ error }} <Btn @click="refresh">{{ l('retry') }}</Btn>
      </p>
      <BeaconLabs v-if="page === 'beaconlabs'" />
      <section v-else-if="page === 'jobs'" class="nw-panel job-list">
        <ul v-if="jobs.length" class="nw-rows">
          <li v-for="j in jobs" :key="j.id">
            <button type="button" class="nw-job-row" data-shot="job" @click="openJob(j.id)">
              <span class="nw-badge" :class="statusTone(j.status)">{{ j.status }}</span>
              <span class="nw-row-main nw-ellipsis">{{ j.summary || j.action }}</span>
              <span class="nw-meta nw-num">{{ j.done }} / {{ j.total }}</span>
              <span class="nw-meta nw-job-when" :title="new Date(j.createdAt).toLocaleString()">#{{ j.id }} · {{ new Date(j.createdAt).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' }) }}</span>
            </button>
          </li>
        </ul>
        <p v-else class="nw-empty">{{ l('noJobs') }}</p>
      </section>
      <Access v-else-if="page === 'access'" />
      <Nodes v-else-if="page === 'nodes'" />
      <component
        :is="
          page === 'overview'
            ? Overview
            : page === 'servers'
              ? Servers
              : page === 'plugins'
                ? Plugins
                : page === 'software'
                  ? SoftwareUpgrade
                  : page === 'spinup'
                    ? CreateServer
                    : page === 'blueprints'
                      ? Blueprints
                      : Definitions
        "
        v-else-if="overview"
        :key="page"
        :page="page"
      />
      <p v-else-if="!error">{{ l('loading') }}</p>
      <JobProgress v-if="job" :id="job" :key="job" @close="job = null" />
      <dialog v-if="excluding" ref="excludeDialog" class="box confirm" @close="excluding = null">
        <h2>{{ $t('network.excludeTitle', { name: excluding.name }) }}</h2>
        <p>{{ l('excludeBody') }}</p>
        <div class="bar end">
          <Btn @click="excludeDialog.close()">{{ l('cancel') }}</Btn>
          <Btn color="primary" :disabled="busy" @click="confirmExclude">{{ l('exclude') }}</Btn>
        </div>
      </dialog>
      <PlanReview
        v-if="review"
        :key="review.plan.hash"
        :review="review"
        @close="review = null"
        @confirm="confirm"
      />
    </template>
  </div>
</template>
<style lang="scss" src="../components/network/network.scss"></style>
