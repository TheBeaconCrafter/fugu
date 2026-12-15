<script setup>
// Fugu: audit log list on the settings page (needs audit.view).
// GET /api/audit and /api/audit/actions, see docs/features/users.md.
import { ref, inject, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format.js'
import { AUDIT_PAGE_SIZE, actionOptions, auditActor, auditDetails, auditQuery, auditTarget } from '@/utils/auditLog.js'

const { t, te, locale } = useI18n()

// same wording as the Audit log page; unknown actions show their raw name
function actionLabel(action) {
  const key = 'users.audit.action.' + String(action).replace(/\./g, '_')
  return te(key) ? t(key) : action
}

const api = inject('api')

const RESULTS = ['all', 'success', 'failed']

const entries = ref([])
const total = ref(0)
const page = ref(1)
const loading = ref(true)
const unavailable = ref(false)
const failed = ref(false)
const actions = ref([])
const action = ref('')
const result = ref('all')
const ip = ref('')

async function get(url, params) {
  // tolerate panels without the audit log (404) instead of toasting
  const res = await api.get(url, params, {}, { unhandledErrors: [404] })
  if (!res) {
    unavailable.value = true
    return null
  }
  return res.data
}

async function load() {
  loading.value = true
  failed.value = false
  try {
    const data = await get('/api/audit', auditQuery({ action: action.value, result: result.value, search: ip.value, page: page.value }))
    if (data) {
      entries.value = data.entries || []
      total.value = (data.paging && data.paging.total) || entries.value.length
    }
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

async function loadActions() {
  try {
    const data = await get('/api/audit/actions')
    if (Array.isArray(data)) actions.value = actionOptions(data)
  } catch {
    actions.value = []
  }
}

const pages = () => Math.max(1, Math.ceil(total.value / AUDIT_PAGE_SIZE))

function go(p) {
  page.value = Math.min(Math.max(1, p), pages())
  load()
}

watch([action, result], () => go(1))

let ipTimer = null
watch(ip, () => {
  clearTimeout(ipTimer)
  ipTimer = setTimeout(() => go(1), 350)
})

onMounted(async () => {
  await load()
  if (!unavailable.value) loadActions()
})
</script>

<template>
  <section class="card audit-log">
    <header class="audit-log-header">
      <div>
        <h2 class="settings-section-title" v-text="t('settings.audit.Title')" />
        <p class="settings-section-description" v-text="t('settings.audit.Description')" />
      </div>
    </header>

    <p v-if="unavailable" class="settings-inline-state">
      <icon name="settings-info" />
      <span v-text="t('settings.audit.Unavailable')" />
    </p>
    <template v-else>
      <div class="list-toolbar audit-toolbar" role="search">
        <label class="select-input">
          <icon name="filter" />
          <span class="sr-only" v-text="t('settings.audit.Action')" />
          <select v-model="action">
            <option value="" v-text="t('settings.audit.AllActions')" />
            <option v-for="a in actions" :key="a.value" :value="a.value" v-text="a.label" />
          </select>
        </label>
        <div class="segmented" role="radiogroup" :aria-label="t('settings.audit.Result')">
          <button
            v-for="r in RESULTS"
            :key="r"
            type="button"
            role="radio"
            :aria-checked="result === r"
            :class="['segment', result === r ? 'active' : '']"
            @click="result = r"
            v-text="t('settings.audit.results.' + r)"
          />
        </div>
        <label class="search-input audit-ip">
          <icon name="search" />
          <span class="sr-only" v-text="t('settings.audit.IpFilter')" />
          <input v-model="ip" type="search" :placeholder="t('settings.audit.IpFilter')" />
        </label>
      </div>

      <p v-if="failed" class="settings-inline-state">
        <icon name="offline-alert" />
        <span v-text="t('settings.audit.LoadFailed')" />
        <btn variant="text" @click="load()" v-text="t('settings.Retry')" />
      </p>
      <div v-else class="audit-table-wrap">
        <table class="data-table audit-table">
          <thead>
            <tr>
              <th scope="col" class="hide-sm" v-text="t('settings.audit.When')" />
              <th scope="col" v-text="t('settings.audit.Action')" />
              <th scope="col" class="hide-sm" v-text="t('settings.audit.Actor')" />
              <th scope="col" class="hide-md" v-text="t('settings.audit.Target')" />
              <th scope="col" class="hide-md" v-text="t('settings.audit.Ip')" />
              <th scope="col" v-text="t('settings.audit.Result')" />
            </tr>
          </thead>
          <tbody v-if="loading">
            <tr v-for="i in 5" :key="i" class="audit-skeleton">
              <td colspan="6"><span class="skeleton" /></td>
            </tr>
          </tbody>
          <tbody v-else-if="entries.length === 0">
            <tr>
              <td colspan="6" class="audit-empty" v-text="t('settings.audit.Empty')" />
            </tr>
          </tbody>
          <tbody v-else>
            <tr v-for="e in entries" :key="e.id">
              <td class="audit-when value hide-sm" :title="formatDateTime(e.createdAt, locale)" v-text="formatRelativeTime(e.createdAt, locale)" />
              <td class="audit-action">
                <span class="audit-action-name truncate" :title="e.action" v-text="actionLabel(e.action)" />
                <span v-if="auditDetails(e.details)" class="audit-sub truncate" :title="auditDetails(e.details, 2000)" v-text="auditDetails(e.details)" />
                <span class="audit-sub truncate show-sm" v-text="auditActor(e, t) + ' · ' + formatRelativeTime(e.createdAt, locale)" />
              </td>
              <td class="hide-sm truncate-cell" v-text="auditActor(e, t)" />
              <td class="hide-md truncate-cell" v-text="auditTarget(e) || '–'" />
              <td class="hide-md value" v-text="e.ip || '–'" />
              <td>
                <span :class="['badge', 'badge-dot', e.success ? 'badge-success' : 'badge-error']" v-text="e.success ? t('settings.audit.results.success') : t('settings.audit.results.failed')" />
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <footer v-if="!failed && total > AUDIT_PAGE_SIZE" class="audit-paging">
        <span class="text-muted" v-text="t('settings.audit.PageOf', { page, pages: pages(), total })" />
        <btn :disabled="page <= 1 || loading" @click="go(page - 1)" v-text="t('settings.audit.Newer')" />
        <btn :disabled="page >= pages() || loading" @click="go(page + 1)" v-text="t('settings.audit.Older')" />
      </footer>
    </template>
  </section>
</template>
