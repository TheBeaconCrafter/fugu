<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import BlDrawer from './BlDrawer.vue'
import BlPager from './BlPager.vue'
import BlState from './BlState.vue'
import { useBeaconLabs } from './context'
import { REPORT_STATUSES, REPORT_TONES, stripAnsi } from '@/utils/beaconlabs'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

const LIMIT = 50
const emit = defineEmits(['close-detail'])
const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const bl = useBeaconLabs()

const status = ref('OPEN')
const search = ref('')
const offset = ref(0)
const items = ref([])
const total = ref(0)
const loading = ref(true)
const error = ref(null)
const counts = computed(() => (bl.ctx.metrics && bl.ctx.metrics.reports) || {})

let seq = 0
async function load() {
  const mine = ++seq
  loading.value = true
  error.value = null
  try {
    const res = await bl.fetch('/reports', { status: status.value, search: search.value.trim(), limit: LIMIT, offset: offset.value })
    if (mine !== seq) return
    items.value = res.items || []
    total.value = res.total || 0
  } catch (e) {
    if (mine === seq) error.value = e
  } finally {
    if (mine === seq) loading.value = false
  }
}

let timer = null
watch(search, () => {
  clearTimeout(timer)
  timer = setTimeout(() => { offset.value = 0; load() }, 250)
})
watch(status, () => { offset.value = 0; load() })
watch(offset, load)

// detail drawer, ?report=<id>
const detailId = computed(() => (route.query.report ? String(route.query.report) : ''))
const detail = ref(null)
const detailError = ref(null)
const newStatus = ref('RESOLVED')
const note = ref('')
const saving = ref(false)
const saveResult = ref(null)
const noteError = ref(false)

async function loadDetail(id) {
  detailError.value = null
  try {
    detail.value = await bl.fetch('/reports/' + encodeURIComponent(id))
  } catch (e) {
    detailError.value = e
  }
}

watch(detailId, id => {
  detail.value = items.value.find(r => String(r.id) === id) || null
  saveResult.value = null
  note.value = ''
  noteError.value = false
  if (id) {
    loadDetail(id).then(() => {
      if (detail.value) newStatus.value = detail.value.status === 'OPEN' ? 'IN_PROGRESS' : detail.value.status
    })
  }
}, { immediate: true })

function open(r) {
  router.push({ query: { ...route.query, report: r.id } })
}

async function saveStatus() {
  noteError.value = false
  saving.value = true
  try {
    saveResult.value = await bl.runAction('reportStatus', { reportId: detail.value.id, status: newStatus.value, reason: note.value })
    // the plugin writes the row itself; give it a moment before reading back
    setTimeout(() => { loadDetail(detail.value.id); load() }, 600)
  } catch (e) {
    if (e && e.field === 'reason') noteError.value = true
  } finally {
    saving.value = false
  }
}

let off = null
onMounted(() => {
  load()
  off = bl.events.on('beaconlabs:changed', () => load())
})
onUnmounted(() => {
  clearTimeout(timer)
  if (off) off()
})
</script>

<template>
  <div class="bl-tab-body">
    <div class="list-toolbar" role="search">
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('beaconlabs.reports.Search')" />
        <input v-model="search" type="search" :placeholder="t('beaconlabs.reports.Search')" @keydown.escape="search = ''" />
      </label>
      <!-- phones: five filters do not fit a segmented control -->
      <label class="select-input bl-xs-only">
        <icon name="filter-variant" />
        <span class="sr-only" v-text="t('beaconlabs.Status')" />
        <select v-model="status">
          <option v-for="s in REPORT_STATUSES" :key="s" :value="s" v-text="counts[s] !== undefined ? t('beaconlabs.reportStatus.' + s) + ' (' + counts[s] + ')' : t('beaconlabs.reportStatus.' + s)" />
          <option value="" v-text="t('beaconlabs.All')" />
        </select>
      </label>
      <div class="segmented bl-hide-xs" role="radiogroup" :aria-label="t('beaconlabs.Status')">
        <button v-for="s in REPORT_STATUSES" :key="s" type="button" role="radio" :aria-checked="status === s" :class="['segment', status === s ? 'active' : '']" @click="status = s">
          <span v-text="t('beaconlabs.reportStatus.' + s)" />
          <span v-if="counts[s] !== undefined" class="segment-count" v-text="counts[s]" />
        </button>
        <button type="button" role="radio" :aria-checked="status === ''" :class="['segment', status === '' ? 'active' : '']" @click="status = ''" v-text="t('beaconlabs.All')" />
      </div>
    </div>

    <div class="card table-card">
      <bl-state v-if="error" :error="error" class="bl-pad" @retry="load()" />
      <bl-state v-else-if="!loading && items.length === 0" :empty="search ? t('beaconlabs.NoMatches') : (status === 'OPEN' ? t('beaconlabs.overview.NoOpenReports') : t('beaconlabs.reports.None'))" class="bl-pad" />
      <table v-else class="data-table bl-table" :aria-busy="loading">
        <thead>
          <tr>
            <th scope="col" v-text="t('beaconlabs.reports.ReportedPlayer')" />
            <th scope="col" class="hide-sm" v-text="t('beaconlabs.action.Reason')" />
            <th scope="col" class="hide-md" v-text="t('beaconlabs.reports.Reporter')" />
            <th scope="col" class="hide-md" v-text="t('beaconlabs.reports.Server')" />
            <th scope="col" v-text="t('beaconlabs.reports.When')" />
            <th scope="col" v-text="t('beaconlabs.Status')" />
          </tr>
        </thead>
        <tbody v-if="loading && items.length === 0">
          <tr v-for="i in 5" :key="i">
            <td><span class="skeleton" style="width: 50%" /></td>
            <td class="hide-sm"><span class="skeleton" style="width: 70%" /></td>
            <td class="hide-md"><span class="skeleton" style="width: 4rem" /></td>
            <td class="hide-md"><span class="skeleton" style="width: 3rem" /></td>
            <td><span class="skeleton" style="width: 4rem" /></td>
            <td><span class="skeleton" style="width: 4rem" /></td>
          </tr>
        </tbody>
        <tbody v-else>
          <tr v-for="r in items" :key="r.id" class="bl-click-row">
            <td class="name-cell">
              <button type="button" class="bl-row-link stretched-link" @click="open(r)"><span class="bl-cell-title truncate" v-text="r.reportedName" /></button>
              <span class="bl-cell-sub truncate show-sm" v-text="r.reason || t('beaconlabs.NoReason')" />
            </td>
            <td class="hide-sm bl-reason-cell"><span class="truncate" :title="r.reason" v-text="r.reason || '-'" /></td>
            <td class="hide-md truncate" v-text="r.reporterName || '-'" />
            <td class="hide-md truncate" v-text="r.serverName || '-'" />
            <td class="bl-nowrap" :title="formatDateTime(r.reportTime, locale)" v-text="formatRelativeTime(r.reportTime, locale)" />
            <td><span :class="['badge', 'badge-dot', REPORT_TONES[r.status] ? 'badge-' + REPORT_TONES[r.status] : '']" v-text="t('beaconlabs.reportStatus.' + r.status)" /></td>
          </tr>
        </tbody>
      </table>
      <bl-pager v-model:offset="offset" :total="total" :limit="LIMIT" />
    </div>

    <bl-drawer :open="!!detailId" :title="detail ? t('beaconlabs.reports.DetailTitle', { name: detail.reportedName }) : t('beaconlabs.reports.Report')" :subtitle="detail ? '#' + detail.id : ''" @close="emit('close-detail', 'report')">
      <bl-state v-if="detailError" :error="detailError" :retry="false" />
      <template v-else-if="detail">
        <div class="bl-badges">
          <span :class="['badge', 'badge-dot', REPORT_TONES[detail.status] ? 'badge-' + REPORT_TONES[detail.status] : '']" v-text="t('beaconlabs.reportStatus.' + detail.status)" />
        </div>
        <dl class="bl-facts bl-facts-compact">
          <div class="bl-fact"><dt v-text="t('beaconlabs.reports.ReportedPlayer')" /><dd><router-link :to="{ query: { tab: 'players', player: detail.reportedUuid } }" v-text="detail.reportedName" /></dd></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.reports.Reporter')" /><dd><router-link :to="{ query: { tab: 'players', player: detail.reporterUuid } }" v-text="detail.reporterName" /></dd></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.action.Reason')" /><dd class="bl-wrap" v-text="detail.reason || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.reports.Server')" /><dd v-text="detail.serverName || '-'" /></div>
          <div class="bl-fact"><dt v-text="t('beaconlabs.reports.When')" /><dd v-text="formatDateTime(detail.reportTime, locale)" /></div>
          <div v-if="detail.handledByName" class="bl-fact"><dt v-text="t('beaconlabs.reports.HandledBy')" /><dd v-text="detail.handledByName" /></div>
          <div v-if="detail.resolutionNote" class="bl-fact"><dt v-text="t('beaconlabs.action.Note')" /><dd class="bl-wrap" v-text="detail.resolutionNote" /></div>
          <div v-if="detail.resolutionTime" class="bl-fact"><dt v-text="t('beaconlabs.reports.Closed')" /><dd v-text="formatDateTime(detail.resolutionTime, locale)" /></div>
        </dl>

        <form v-if="bl.canManage.value" class="bl-drawer-actions bl-status-form" @submit.prevent="saveStatus()">
          <h3 class="bl-subtitle" v-text="t('beaconlabs.reports.ChangeStatus')" />
          <div class="segmented bl-wrap-segmented" role="radiogroup" :aria-label="t('beaconlabs.Status')">
            <button v-for="s in REPORT_STATUSES" :key="s" type="button" role="radio" :aria-checked="newStatus === s" :class="['segment', newStatus === s ? 'active' : '']" :disabled="!bl.canAct.value" @click="newStatus = s" v-text="t('beaconlabs.reportStatus.' + s)" />
          </div>
          <label class="bl-field">
            <span class="bl-field-label" v-text="t('beaconlabs.reports.NoteOptional')" />
            <input v-model="note" class="bl-input" maxlength="255" :disabled="!bl.canAct.value" />
            <span v-if="noteError" class="bl-field-error" v-text="t('beaconlabs.invalid.reason')" />
          </label>
          <div class="bl-action-row">
            <btn color="primary" :disabled="!bl.canAct.value || saving" @click="saveStatus()"><icon v-if="saving" name="loading" spin />{{ t('beaconlabs.reports.SaveStatus') }}</btn>
          </div>
          <p v-if="bl.readOnly.value" class="bl-hint"><icon name="lock" />{{ t('beaconlabs.ActionsReadOnly') }}</p>
          <template v-if="saveResult">
            <code class="bl-command">{{ saveResult.command }}</code>
            <pre v-if="saveResult.output && saveResult.output.length" class="bl-console"><template v-for="(line, i) in saveResult.output" :key="i">{{ stripAnsi(line) }}
</template></pre>
          </template>
        </form>
      </template>
    </bl-drawer>
  </div>
</template>
