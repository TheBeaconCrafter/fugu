<script setup>
import { ref, computed, watch, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import AuditTable from '@/components/user/AuditTable.vue'
import {
  AUDIT_RANGES,
  auditFiltersFromQuery,
  auditFiltersToParams,
  auditFiltersToQuery,
  groupAuditActions
} from '@/utils/users'

const api = inject('api')
const { t, te } = useI18n()
const route = useRoute()
const router = useRouter()

const filters = computed(() => auditFiltersFromQuery(route.query))
const entries = ref([])
const paging = ref({})
const loading = ref(true)
const loadError = ref(false)
const actions = ref([])
const actorName = ref('')
let requestId = 0

const actionGroups = computed(() => groupAuditActions(actions.value))

function setFilters(patch, resetPage = true) {
  const next = { ...filters.value, ...patch }
  if (resetPage && !('page' in patch)) next.page = 1
  router.replace({ query: auditFiltersToQuery(next) })
}

async function load() {
  const id = ++requestId
  loading.value = true
  loadError.value = false
  try {
    const data = await api.audit.search(auditFiltersToParams(filters.value))
    if (id !== requestId) return
    entries.value = data.entries || []
    paging.value = data.paging || {}
  } catch (e) {
    if (id === requestId) loadError.value = true
  } finally {
    if (id === requestId) loading.value = false
  }
}

// name for the actor chip; the first entry carries it when it is in the page
async function resolveActor() {
  actorName.value = ''
  const actor = filters.value.actor
  if (!actor) return
  const hit = entries.value.find(e => String(e.actorId) === actor && e.actorName)
  if (hit) {
    actorName.value = hit.actorName
    return
  }
  if (api.auth.hasScope('users.info.view')) {
    try {
      const u = await api.user.get(actor)
      actorName.value = u.username
    } catch {
      // unknown or deleted user, show the id
    }
  }
}

function actionLabel(action) {
  const key = 'users.audit.action.' + String(action).replace(/\./g, '_')
  return te(key) ? t(key) : action
}

function groupLabel(group) {
  const key = 'users.audit.group.' + group
  return te(key) ? t(key) : group
}

const chips = computed(() => {
  const f = filters.value
  const out = []
  if (f.actor) out.push({ key: 'actor', label: t('users.audit.ChipActor', { name: actorName.value || '#' + f.actor }), clear: { actor: '' } })
  if (f.targetType || f.targetId) out.push({ key: 'target', label: t('users.audit.ChipTarget', { name: [f.targetType, f.targetId].filter(Boolean).join(' ') }), clear: { targetType: '', targetId: '' } })
  if (f.ip) out.push({ key: 'ip', label: t('users.audit.ChipIp', { ip: f.ip }), clear: { ip: '' } })
  return out
})

const hasFilters = computed(() => {
  const f = filters.value
  return !!(f.action || f.actor || f.targetType || f.targetId || f.ip || f.success || f.range !== 'any')
})

watch(() => route.query, () => {
  if (route.name !== 'AuditLog') return
  load().then(resolveActor)
})

onMounted(async () => {
  load().then(resolveActor)
  try {
    actions.value = await api.audit.actions()
  } catch {
    actions.value = []
  }
})
</script>

<template>
  <div class="page audit-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('users.audit.Title')" />
        <p class="page-description" v-text="t('users.audit.Description')" />
      </div>
      <div class="page-actions">
        <btn :disabled="loading" @click="load()"><icon name="reload" />{{ t('users.Refresh') }}</btn>
      </div>
    </div>

    <div class="list-toolbar audit-toolbar" role="search">
      <label class="select-input audit-action-select">
        <icon name="filter" />
        <span class="sr-only" v-text="t('users.audit.Action')" />
        <select :value="filters.action" @change="setFilters({ action: $event.target.value })">
          <option value="" v-text="t('users.audit.AllActions')" />
          <optgroup v-for="g in actionGroups" :key="g.group" :label="groupLabel(g.group)">
            <option :value="g.group + '.*'" v-text="t('users.audit.AllInGroup', { group: groupLabel(g.group) })" />
            <option v-for="a in g.actions" :key="a" :value="a" v-text="actionLabel(a)" />
          </optgroup>
          <option v-if="filters.action && !actions.includes(filters.action) && !filters.action.endsWith('*')" :value="filters.action" v-text="filters.action" />
        </select>
      </label>
      <div class="segmented" role="radiogroup" :aria-label="t('users.audit.Result')">
        <button
          v-for="s in ['', 'true', 'false']"
          :key="s"
          type="button"
          role="radio"
          :aria-checked="filters.success === s"
          :class="['segment', filters.success === s ? 'active' : '']"
          @click="setFilters({ success: s })"
          v-text="t('users.audit.result.' + (s || 'all'))"
        />
      </div>
      <label class="select-input">
        <icon name="time-range" />
        <span class="sr-only" v-text="t('users.audit.Range')" />
        <select :value="filters.range" @change="setFilters({ range: $event.target.value })">
          <option v-for="r in AUDIT_RANGES" :key="r" :value="r" v-text="t('users.audit.range.' + r)" />
        </select>
      </label>
      <btn v-if="hasFilters" variant="text" @click="router.replace({ query: {} })"><icon name="close" />{{ t('users.ClearFilters') }}</btn>
    </div>

    <div v-if="chips.length > 0" class="filter-chips">
      <button v-for="c in chips" :key="c.key" type="button" class="filter-chip" :aria-label="t('users.RemoveFilter', { filter: c.label })" @click="setFilters(c.clear)">
        <span class="truncate" v-text="c.label" />
        <icon name="close" />
      </button>
    </div>

    <audit-table
      :entries="entries"
      :paging="paging"
      :limit="filters.limit"
      :loading="loading"
      :error="loadError"
      filterable
      @retry="load()"
      @filter="setFilters($event)"
      @update:page="setFilters({ page: $event }, false)"
      @update:limit="setFilters({ limit: $event })"
    />
  </div>
</template>
