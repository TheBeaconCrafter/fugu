<script setup>
import { ref, computed, watch, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import AuditTable from '@/components/user/AuditTable.vue'
import {
  AUDIT_RANGES,
  auditActorValue,
  auditFiltersFromQuery,
  auditFiltersToParams,
  auditFiltersToQuery,
  auditTargetPatch,
  auditTargetTypeKey,
  auditTargetValue,
  auditWhoPatch,
  auditWhoValue,
  groupAuditActions,
  groupAuditTargets
} from '@/utils/users'
import { debounce } from '@/utils/timing'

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
const actors = ref([])
const targets = ref([])
const filtersOpen = ref(false)
const searchText = ref(filters.value.q)
let requestId = 0

const actionGroups = computed(() => groupAuditActions(actions.value))
const targetGroups = computed(() => groupAuditTargets(targets.value))
const whoValue = computed(() => auditWhoValue(filters.value))
const targetValue = computed(() => auditTargetValue(filters.value))

const people = computed(() => actors.value.filter(a => a.type === 'user'))
const clients = computed(() => actors.value.filter(a => a.type === 'client'))
const others = computed(() => actors.value.filter(a => a.type === 'system' || a.type === 'anonymous'))

// a filter from a link or the details drawer that the lists don't contain still shows in its select
const whoMissing = computed(() => {
  const v = whoValue.value
  return v && !actors.value.some(a => auditActorValue(a) === v) ? v : ''
})
const targetMissing = computed(() => {
  const f = filters.value
  if (!f.targetType || !f.targetId) return ''
  return targets.value.some(tg => tg.type === f.targetType && tg.id === f.targetId) ? '' : targetValue.value
})

function setFilters(patch, resetPage = true) {
  const next = { ...filters.value, ...patch }
  if (resetPage && !('page' in patch)) next.page = 1
  router.replace({ query: auditFiltersToQuery(next) })
}

const pushSearch = debounce(q => setFilters({ q: q.trim() }), 300)
watch(searchText, q => {
  if (q.trim() !== filters.value.q) pushSearch(q)
})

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

function actionLabel(action) {
  const key = 'users.audit.action.' + String(action).replace(/\./g, '_')
  return te(key) ? t(key) : action
}

function groupLabel(group) {
  const key = 'users.audit.group.' + group
  return te(key) ? t(key) : group
}

function typeLabel(type) {
  const key = auditTargetTypeKey(type)
  return te(key) ? t(key) : type
}

function actorLabel(a) {
  if (a.type === 'system' || a.type === 'anonymous') return t('users.audit.actorType.' + a.type)
  if (a.type === 'client') return a.name ? t('users.audit.ClientOf', { client: a.clientId, name: a.name }) : a.clientId
  return a.name || '#' + a.id
}

function whoMissingLabel(v) {
  if (v.startsWith('user:')) return '#' + v.slice(5)
  if (v.startsWith('client:')) return v.slice(7)
  return t('users.audit.actorType.' + v)
}

const chips = computed(() => {
  const f = filters.value
  const out = []
  if (f.ip) out.push({ key: 'ip', label: t('users.audit.ChipIp', { ip: f.ip }), clear: { ip: '' } })
  return out
})

// filters behind the phone toggle
const filterCount = computed(() => {
  const f = filters.value
  return [whoValue.value, targetValue.value, f.action, f.range !== 'any' ? f.range : '', f.success].filter(Boolean).length
})

const hasFilters = computed(() => {
  const f = filters.value
  return !!(f.q || f.action || f.actor || f.actorType || f.client || f.targetType || f.targetId || f.ip || f.success || f.range !== 'any')
})

function clearFilters() {
  searchText.value = ''
  router.replace({ query: {} })
}

watch(() => route.query, () => {
  if (route.name !== 'AuditLog') return
  if (searchText.value.trim() !== filters.value.q) searchText.value = filters.value.q
  load()
})

onMounted(async () => {
  load()
  const [a, p, tg] = await Promise.allSettled([api.audit.actions(), api.audit.actors(), api.audit.targets()])
  actions.value = a.status === 'fulfilled' ? a.value || [] : []
  actors.value = p.status === 'fulfilled' ? p.value || [] : []
  targets.value = tg.status === 'fulfilled' ? tg.value || [] : []
})
</script>

<template>
  <div class="page audit-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('users.audit.Title')" />
      </div>
      <div class="page-actions">
        <btn :disabled="loading" @click="load()"><icon name="reload" />{{ t('users.Refresh') }}</btn>
      </div>
    </div>

    <div class="list-toolbar audit-toolbar" role="search">
      <label class="search-input">
        <icon :name="loading && searchText ? 'loading' : 'search'" :spin="loading && !!searchText" />
        <span class="sr-only" v-text="t('users.audit.Search')" />
        <input v-model="searchText" type="search" :placeholder="t('users.audit.Search')" @keydown.escape="searchText = ''" />
      </label>
      <button type="button" :class="['button', 'neutral', 'filters-toggle', filtersOpen ? 'is-open' : '']" :aria-expanded="filtersOpen" @click="filtersOpen = !filtersOpen">
        <icon name="filter" />{{ t('users.Filters') }}<span v-if="filterCount" class="segment-count" v-text="filterCount" />
      </button>
      <div :class="['user-filters', 'audit-filters', filtersOpen ? 'is-open' : '']">
        <label class="select-input">
          <span class="select-label" v-text="t('users.audit.Who')" />
          <select :value="whoValue" @change="setFilters(auditWhoPatch($event.target.value))">
            <option value="" v-text="t('users.audit.Anyone')" />
            <optgroup v-if="people.length" :label="t('users.audit.People')">
              <option v-for="a in people" :key="auditActorValue(a)" :value="auditActorValue(a)" v-text="actorLabel(a)" />
            </optgroup>
            <optgroup v-if="clients.length" :label="t('users.audit.actorType.client')">
              <option v-for="a in clients" :key="auditActorValue(a)" :value="auditActorValue(a)" v-text="actorLabel(a)" />
            </optgroup>
            <option v-for="a in others" :key="auditActorValue(a)" :value="auditActorValue(a)" v-text="actorLabel(a)" />
            <option v-if="whoMissing" :value="whoMissing" v-text="whoMissingLabel(whoMissing)" />
          </select>
        </label>
        <label class="select-input">
          <span class="select-label" v-text="t('users.audit.On')" />
          <select :value="targetValue" @change="setFilters(auditTargetPatch($event.target.value))">
            <option value="" v-text="t('users.audit.Anything')" />
            <optgroup v-for="g in targetGroups" :key="g.type" :label="typeLabel(g.type)">
              <option :value="g.type + '|'" v-text="t('users.audit.AnyOfType', { type: typeLabel(g.type) })" />
              <option v-for="tg in g.items" :key="tg.id" :value="g.type + '|' + tg.id" v-text="tg.name || tg.id" />
            </optgroup>
            <option v-if="targetMissing" :value="targetMissing" v-text="filters.targetId" />
          </select>
        </label>
        <label class="select-input">
          <span class="select-label" v-text="t('users.audit.Action')" />
          <select :value="filters.action" @change="setFilters({ action: $event.target.value })">
            <option value="" v-text="t('users.audit.AllActions')" />
            <optgroup v-for="g in actionGroups" :key="g.group" :label="groupLabel(g.group)">
              <option :value="g.group + '.*'" v-text="t('users.audit.AllInGroup', { group: groupLabel(g.group) })" />
              <option v-for="a in g.actions" :key="a" :value="a" v-text="actionLabel(a)" />
            </optgroup>
            <option v-if="filters.action && !actions.includes(filters.action) && !filters.action.endsWith('*')" :value="filters.action" v-text="filters.action" />
          </select>
        </label>
        <label class="select-input">
          <span class="select-label" v-text="t('users.audit.When')" />
          <select :value="filters.range" @change="setFilters({ range: $event.target.value })">
            <option v-for="r in AUDIT_RANGES" :key="r" :value="r" v-text="t('users.audit.range.' + r)" />
          </select>
        </label>
        <label class="select-input">
          <span class="select-label" v-text="t('users.audit.Result')" />
          <select :value="filters.success" @change="setFilters({ success: $event.target.value })">
            <option v-for="s in ['', 'true', 'false']" :key="s" :value="s" v-text="t('users.audit.result.' + (s || 'all'))" />
          </select>
        </label>
        <btn v-if="hasFilters" variant="text" @click="clearFilters()"><icon name="close" />{{ t('users.ClearFilters') }}</btn>
      </div>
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
