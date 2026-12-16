<script setup>
// Every network server in one dense table: a compact filter bar, short proxy
// tags instead of full proxy names, and bulk actions for the selection.
import { computed, inject, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import SoftwareIcon from './SoftwareIcon.vue'
import ServerMenu from './ServerMenu.vue'
import MemberDrawer from './MemberDrawer.vue'
import Exclusions from './Exclusions.vue'
import Btn from '@/components/ui/Btn.vue'
import { inventoryGroups } from '@/utils/network'
import { activeFilters, commonVersions, filterOptions, isTemporary, minutesLeft, proxyLabels, serverRows } from '@/utils/networkView'

const { overview, excluded, rows, l, net, plan, edit, has, name, preview } = inject('network')
const { t } = useI18n()
const route = useRoute()
const filters = ref({
  search: '',
  software: '',
  nodeName: '',
  proxy: route.query.proxy || '',
  status: '',
  groups: '',
  temporary: !!route.query.temporary
})
const sort = ref('name'),
  dir = ref(1),
  selected = ref([]),
  member = ref(),
  action = ref('start'),
  group = ref(''),
  grouping = ref(''),
  collapsed = ref(new Set()),
  now = ref(Date.now())
const timer = setInterval(() => (now.value = Date.now()), 30000)
onUnmounted(() => clearInterval(timer))
watch(excluded, (list) => {
  selected.value = selected.value.filter((id) => !list.some((s) => s.serverId === id))
})

const labels = computed(() => proxyLabels(overview.value.proxies || []))
const proxyName = (id) => overview.value.proxies?.find((p) => p.serverId === id)?.name || name(id)
const filtered = computed(() => serverRows(rows.value, filters.value, sort.value, dir.value))
// versions other than the one most servers of that software run
const common = computed(() => commonVersions(rows.value))
const outlier = (r) => !!r.version && common.value.get(r.software) !== r.version
const selects = computed(() => [
  { key: 'software', label: l('software'), options: filterOptions(rows.value, 'software') },
  { key: 'nodeName', label: l('node'), options: filterOptions(rows.value, 'nodeName') },
  {
    key: 'proxy',
    label: l('proxy'),
    options: [
      ...(overview.value.proxies || []).map((p) => ({
        value: p.serverId,
        label: labels.value.get(p.serverId),
        count: rows.value.filter((r) => r.onProxies?.includes(p.serverId)).length
      })),
      { value: 'none', label: l('noProxy'), count: rows.value.filter((r) => r.role !== 'proxy' && !r.onProxies?.length).length }
    ]
  },
  {
    key: 'status',
    label: l('status'),
    options: ['online', 'offline'].map((v) => ({ value: v, label: l(v), count: serverRows(rows.value, { status: v }).length }))
  },
  { key: 'groups', label: l('groups'), options: filterOptions(rows.value, 'groups') }
])
const narrowed = computed(() => activeFilters(filters.value) > 0 || !!filters.value.search)
function clearFilters() {
  filters.value = { search: '', software: '', nodeName: '', proxy: '', status: '', groups: '', temporary: false }
}

const columns = ['name', 'software', 'proxies', 'players', 'nodeName', 'port', 'groups']
const sortable = { name: 'name', software: 'software', players: 'players', nodeName: 'nodeName', port: 'port' }
function sortBy(k) {
  if (!sortable[k]) return
  dir.value = sort.value === sortable[k] ? -dir.value : 1
  sort.value = sortable[k]
}

const actions = ['start', 'stop', 'restart', 'software-upgrade', 'plugin-upgrade', 'config-apply', 'backup', 'addGroup']
if (has('network.servers.create') && has('server.delete')) actions.push('teardown')
function bulk() {
  const servers = [...selected.value],
    a = action.value
  if (a === 'addGroup') {
    const g = overview.value.groups.find((g) => g.name === group.value)
    if (!g) return
    const data = {
      name: g.name,
      description: g.description,
      servers: [...new Set([...(g.servers || []), ...servers])],
      match: g.match,
      vars: g.vars
    }
    return preview(l(a), data, async () => {
      await net.updateGroup(g.name, data)
    })
  }
  if (['start', 'stop', 'restart'].includes(a)) return plan('power', { servers, action: a })
  plan(a, a === 'teardown' ? { servers } : { selector: { servers } })
}
const allChecked = computed(() => !!filtered.value.length && filtered.value.every((r) => selected.value.includes(r.serverId)))
function toggleAll() {
  selected.value = allChecked.value ? [] : filtered.value.map((r) => r.serverId)
}
const left = (r) => (now.value, minutesLeft(r))
onMounted(() => {
  member.value = rows.value.find((r) => r.serverId === route.query.server)
})
</script>
<template>
  <div class="nw-filters nw-server-filters">
    <input v-model="filters.search" class="nw-search" type="search" :placeholder="l('searchServers')" :aria-label="l('search')" />
    <div class="nw-filter-scroll">
      <select
        v-for="s in selects"
        :key="s.key"
        v-model="filters[s.key]"
        class="nw-select"
        :class="{ active: filters[s.key] }"
        :aria-label="s.label"
      >
        <option value="">{{ s.label }}</option>
        <option v-for="o in s.options" :key="o.value" :value="o.value">{{ o.label || o.value }} · {{ o.count }}</option>
      </select>
      <button type="button" class="nw-toggle-chip" :aria-pressed="filters.temporary" @click="filters.temporary = !filters.temporary">
        {{ l('temporaryOnly') }}
      </button>
      <select v-model="grouping" class="nw-select" :class="{ active: grouping }" :aria-label="l('groupBy')" @change="collapsed.clear()">
        <option value="">{{ l('noGrouping') }}</option>
        <option value="onProxies">{{ l('groupByProxy') }}</option>
        <option value="groups">{{ l('groupByGroup') }}</option>
      </select>
    </div>
    <span class="nw-count">{{ t('network.shownCount', { n: filtered.length, total: rows.length }) }}</span>
    <button v-if="narrowed" type="button" class="nw-link" @click="clearFilters">{{ l('clear') }}</button>
  </div>

  <div class="nw-panel nw-table-wrap">
    <table class="nw-table">
      <thead>
        <tr>
          <th v-if="edit" class="nw-check">
            <input type="checkbox" :aria-label="l('selectAll')" :checked="allChecked" @change="toggleAll" />
          </th>
          <th
            v-for="k in columns"
            :key="k"
            :class="['col-' + k, { 'nw-num': ['players', 'port'].includes(k) }]"
            :aria-sort="sortable[k] && sort === sortable[k] ? (dir === 1 ? 'ascending' : 'descending') : undefined"
          >
            <button v-if="sortable[k]" type="button" class="nw-sort" @click="sortBy(k)">
              {{ l(k === 'nodeName' ? 'node' : k) }}<span v-if="sort === sortable[k]" aria-hidden="true">{{ dir === 1 ? ' ↑' : ' ↓' }}</span>
            </button>
            <template v-else>{{ l(k) }}</template>
          </th>
          <th v-if="edit" class="nw-menu"><span class="sr-only">{{ l('moreActions') }}</span></th>
        </tr>
      </thead>
      <tbody v-for="[key, list] in inventoryGroups(filtered, grouping)" :key="key">
        <tr v-if="grouping" class="nw-group-row">
          <th :colspan="columns.length + (edit ? 2 : 0)">
            <button
              type="button"
              class="nw-sort"
              :aria-expanded="!collapsed.has(key)"
              @click="collapsed.has(key) ? collapsed.delete(key) : collapsed.add(key)"
            >
              {{ collapsed.has(key) ? '▸' : '▾' }}
              {{ key ? (grouping === 'groups' ? key : proxyName(key)) : l('unassigned') }}
              <span class="nw-meta">{{ list.length }}</span>
            </button>
          </th>
        </tr>
        <tr
          v-for="r in collapsed.has(key) ? [] : list"
          :key="r.serverId"
          :aria-selected="selected.includes(r.serverId)"
          @click="member = r"
        >
          <td v-if="edit" class="nw-check" @click.stop>
            <input v-model="selected" type="checkbox" :value="r.serverId" :aria-label="r.name" />
          </td>
          <td class="col-name">
            <span class="nw-row-title">
              <span
                class="nw-dot"
                :class="{ up: r.running }"
                :title="l(r.running == null ? 'unknown' : r.running ? 'online' : 'offline')"
              />
              <button type="button" class="nw-name" :title="r.name">{{ r.name }}</button>
              <span v-if="isTemporary(r)" class="nw-badge accent" :title="l('temporary')">{{
                left(r) != null ? t('network.minutesLeftShort', { n: left(r) }) : l('temporary')
              }}</span>
              <span v-if="r.role === 'proxy'" class="nw-badge">{{ l('proxy') }}</span>
            </span>
          </td>
          <td class="col-software">
            <span class="nw-sw">
              <SoftwareIcon :software="r.software" :version="r.version" :size="16" />
              <span class="nw-sw-name">{{ r.software }}</span>
              <span :class="{ 'nw-drift': outlier(r) }" :title="outlier(r) ? t('network.otherVersion', { version: common.get(r.software) }) : undefined">{{ r.version || '—' }}</span>
            </span>
          </td>
          <td class="col-proxies">
            <span class="nw-tags">
              <span v-for="id in r.onProxies" :key="id" class="nw-tag" :title="proxyName(id)">{{ labels.get(id) || name(id) }}</span>
              <span v-if="r.role !== 'proxy' && !r.onProxies?.length" class="nw-meta">—</span>
            </span>
          </td>
          <td class="col-players nw-num">
            {{ r.players ?? '—' }}<span v-if="r.maxPlayers" class="nw-meta"> / {{ r.maxPlayers }}</span>
          </td>
          <td class="col-nodeName">{{ r.nodeName }}</td>
          <td class="col-port nw-num">{{ r.port }}</td>
          <td class="col-groups">
            <span class="nw-tags">
              <span v-for="g in (r.groups || []).slice(0, 2)" :key="g" class="nw-badge">{{ g }}</span>
              <span v-if="r.groups?.length > 2" class="nw-meta" :title="r.groups.join(', ')">+{{ r.groups.length - 2 }}</span>
            </span>
          </td>
          <td v-if="edit" class="nw-menu"><ServerMenu :server="r" /></td>
        </tr>
      </tbody>
    </table>
    <p v-if="!filtered.length" class="nw-empty">{{ l('noMatches') }}</p>
  </div>

  <div v-if="edit && selected.length" class="nw-actionbar">
    <strong>{{ t('network.selectedCount', selected.length) }}</strong>
    <button type="button" class="nw-link quiet" @click="selected = []">{{ l('clear') }}</button>
    <span class="nw-spacer" />
    <select v-model="action" class="nw-select" :aria-label="l('action')">
      <option v-for="a in actions" :key="a" :value="a">{{ l(a) }}</option>
    </select>
    <select v-if="action === 'addGroup'" v-model="group" class="nw-select" :aria-label="l('groups')">
      <option value="" disabled>{{ l('groups') }}</option>
      <option v-for="g in overview.groups" :key="g.name" :value="g.name">{{ g.name }}</option>
    </select>
    <router-link
      v-if="['software-upgrade', 'plugin-upgrade', 'config-apply'].includes(action)"
      class="button primary"
      :to="{
        path: '/network/' + action.split('-')[0].replace(/^plugin$/, 'plugins'),
        query: { servers: selected.join(',') }
      }"
      >{{ l('continue') }}</router-link
    >
    <Btn v-else color="primary" :disabled="action === 'addGroup' && !group" @click="bulk">{{ l('review') }}</Btn>
  </div>
  <Exclusions />
  <MemberDrawer v-if="member" :member="member" @close="member = null" />
</template>
<style scoped lang="scss">
.nw-filters.nw-server-filters {
  flex-wrap: nowrap;
}
.nw-filters.nw-server-filters .nw-search {
  flex: 0 1 260px;
}
.nw-filter-scroll {
  display: flex;
  gap: 8px;
  min-width: 0;
  overflow-x: auto;
  scrollbar-width: none;
}
.nw-filter-scroll::-webkit-scrollbar {
  display: none;
}
.nw-filter-scroll > * {
  flex: none;
}
.nw-table-wrap {
  overflow-x: auto;
}
.nw-table {
  width: 100%;
  border-collapse: collapse;
  font-size: var(--text-sm);
  white-space: nowrap;
}
.nw-table th,
.nw-table td {
  padding: 0 12px;
  height: 40px;
  text-align: left;
  border-bottom: 1px solid var(--border);
  background: none;
}
.nw-table thead th {
  height: 38px;
  font-weight: var(--weight-medium);
  color: var(--fg-subtle);
  font-size: var(--text-xs);
}
.nw-table tbody tr {
  cursor: pointer;
}
.nw-table tbody tr:hover td {
  background: var(--surface-hover);
}
.nw-table tbody tr[aria-selected='true'] td {
  background: var(--nav-active);
}
.nw-table tbody:last-child tr:last-child td {
  border-bottom: 0;
}
.nw-table th.nw-num,
.nw-table td.nw-num {
  text-align: right;
}
.nw-check {
  width: 20px;
  padding-right: 0 !important;
}
.nw-menu {
  width: 32px;
  padding: 0 6px !important;
}
.nw-sort {
  background: none;
  border: 0;
  padding: 0;
  font: inherit;
  color: inherit;
  cursor: pointer;
}
.nw-sort:hover {
  color: var(--fg);
}
.nw-group-row th {
  background: var(--surface-inset) !important;
  color: var(--fg);
  font-size: var(--text-sm);
}
.col-name {
  max-width: 320px;
}
.nw-name {
  background: none;
  border: 0;
  padding: 0;
  font: inherit;
  color: var(--fg);
  font-weight: var(--weight-medium);
  cursor: pointer;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
}
.nw-sw {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-variant-numeric: tabular-nums;
}
.nw-sw-name {
  text-transform: capitalize;
  color: var(--fg-muted);
}
.nw-drift {
  color: var(--warning);
}
.nw-actionbar :deep(.button) {
  text-decoration: none;
}

// phones: each row becomes a two line card
@media (max-width: 720px) {
  .nw-filters.nw-server-filters {
    flex-wrap: wrap;
  }
  .nw-filters.nw-server-filters .nw-search {
    flex: 1 1 200px;
  }
  .nw-filter-scroll {
    flex: 1 1 100%;
    order: 2;
  }
  .nw-table thead {
    display: none;
  }
  .nw-table,
  .nw-table tbody {
    display: block;
  }
  .nw-table tbody tr:not(.nw-group-row) {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    grid-template-areas:
      'check name menu'
      'check meta menu';
    align-items: center;
    column-gap: 10px;
    padding: 10px 8px 10px 12px;
    border-bottom: 1px solid var(--border);
  }
  .nw-table tbody tr.nw-group-row {
    display: block;
  }
  .nw-table tbody tr.nw-group-row th {
    display: block;
    height: auto;
    padding: 8px 12px;
  }
  .nw-table td {
    height: auto;
    padding: 0;
    border: 0;
  }
  .nw-table tbody tr:not(.nw-group-row) td.nw-check {
    grid-area: check;
  }
  .nw-table td.col-name {
    grid-area: name;
    max-width: none;
    min-width: 0;
  }
  .nw-table td.nw-menu {
    grid-area: menu;
  }
  .nw-table td.col-software {
    grid-area: meta;
  }
  .nw-table td.col-proxies {
    grid-area: meta;
    justify-self: end;
  }
  .nw-table td.col-players,
  .nw-table td.col-nodeName,
  .nw-table td.col-port,
  .nw-table td.col-groups {
    display: none;
  }
  .col-name .nw-row-title {
    display: flex;
  }
}
</style>
