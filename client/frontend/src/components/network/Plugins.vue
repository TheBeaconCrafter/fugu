<script setup>
// Plugins across the network. Updates come first: what can be updated, to
// which version, on which servers, one click each. "All plugins" lists every
// plugin once with a detail panel; "By server" is the per-server view.
import { computed, inject, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import PluginAction from './PluginAction.vue'
import { split } from '@/utils/network'
import { filterPlugins, pluginList, serverPlugins } from '@/utils/networkPlugins'
import { loadUpdates, sourceLabel, updateAllRequest, updateRequest } from '@/utils/networkPluginUpdates'
import { formatRelativeTime } from '@/utils/format'

const { api, net, rows, l, edit, run, plan, name } = inject('network')
const { t, locale } = useI18n()
const route = useRoute()

const tab = ref(route.query.show || route.query.servers ? 'all' : 'updates')
const matrix = ref(),
  updates = ref(),
  loading = ref(true),
  restart = ref('none'),
  open = ref(new Set()),
  search = ref(''),
  show = ref(route.query.show === 'drift' ? 'drift' : 'all'),
  selectedId = ref(''),
  action = ref(null),
  preselect = ref(split(route.query.servers || '')),
  expandedServer = ref('')

const list = computed(() => pluginList(matrix.value, rows.value))
const shown = computed(() => filterPlugins(list.value, { search: search.value, show: show.value }))
const selected = computed(() => list.value.find((p) => p.id === selectedId.value))
const byServer = computed(() => serverPlugins(list.value, rows.value))
const ready = computed(() => (updates.value?.updates || []).filter((u) => u.servers.length))
const held = computed(() => (updates.value?.updates || []).filter((u) => u.held.length))
const affected = computed(() => new Set(ready.value.flatMap((u) => u.servers.map((s) => s.serverId))).size)
const bundle = computed(() => updateAllRequest(ready.value, restart.value))
const members = computed(() => new Map(rows.value.map((r) => [r.serverId, r])))

async function load() {
  loading.value = true
  await run(async () => {
    matrix.value = await net.getPlugins()
    updates.value = await loadUpdates(api, list.value)
  })
  loading.value = false
}
onMounted(load)

// the detail opens as a sheet below the two pane width
const narrow = ref(false)
let media
onMounted(() => {
  media = window.matchMedia('(max-width: 1100px)')
  narrow.value = media.matches
  media.addEventListener('change', onMedia)
})
onUnmounted(() => media?.removeEventListener('change', onMedia))
const onMedia = (e) => (narrow.value = e.matches)
const sheet = ref()
watch([selectedId, narrow], () => {
  if (narrow.value && selectedId.value) requestAnimationFrame(() => sheet.value?.showModal?.())
})
watch(
  list,
  (l) => {
    if (!narrow.value && !selectedId.value && l.length && tab.value === 'all') selectedId.value = shown.value[0]?.id || ''
  },
  { immediate: true }
)
watch(tab, (v) => {
  if (v === 'all' && !narrow.value && !selectedId.value) selectedId.value = shown.value[0]?.id || ''
})

function toggle(key) {
  const next = new Set(open.value)
  next.has(key) ? next.delete(key) : next.add(key)
  open.value = next
}
const key = (u) => u.plugin + ':' + (u.software || '')
const fromVersions = (u) => [...new Set(u.servers.map((s) => s.from))].sort((a, b) => b.localeCompare(a, 'en', { numeric: true }))
const variantLine = (u) =>
  (u.variants || [])
    .filter((v) => v.file || v.platform || v.software)
    .map((v) => `${cap(v.software || v.platform)}: ${v.file || u.name} ${v.version || v.versions?.[0] || u.latest}`)
    .join(' · ')
const cap = (s = '') => s.charAt(0).toUpperCase() + s.slice(1)
const pluginRowFor = (u) => list.value.find((p) => p.id === u.plugin)

function update(u) {
  if (u.live) return plan('plugin-upgrade', updateRequest(u, { restart: restart.value }))
  // without the update endpoint the catalog project is not known yet: ask
  const p = pluginRowFor(u)
  if (p) action.value = { plugin: p, operation: 'plugin-upgrade', servers: u.servers.map((s) => s.serverId) }
}
function updateAll() {
  if (bundle.value) plan('plugin-upgrade', bundle.value)
}
function act(plugin, operation) {
  const servers = preselect.value.length
    ? preselect.value.filter((id) => (operation === 'plugin-install' ? !plugin.servers.includes(id) : plugin.servers.includes(id)))
    : null
  sheet.value?.close?.()
  action.value = { plugin, operation, servers }
}
const reason = (h) => t('network.heldReason.' + (h.reason || 'other'), { mc: h.mc || members.value.get(h.serverId)?.version || '' })
const checked = computed(() => (updates.value?.checkedAt ? formatRelativeTime(updates.value.checkedAt, locale.value) : ''))
</script>
<template>
  <div class="nw-plugins">
    <div class="nw-tabs" role="tablist" :aria-label="l('plugins')">
      <button type="button" role="tab" data-shot="tab-updates" :aria-selected="tab === 'updates'" @click="tab = 'updates'">
        {{ l('updates') }} <span v-if="ready.length" class="nw-badge">{{ ready.length }}</span>
      </button>
      <button type="button" role="tab" data-shot="tab-all" :aria-selected="tab === 'all'" @click="tab = 'all'">
        {{ l('allPlugins') }} <span class="nw-badge">{{ list.length }}</span>
      </button>
      <button type="button" role="tab" data-shot="tab-servers" :aria-selected="tab === 'servers'" @click="tab = 'servers'">
        {{ l('byServer') }}
      </button>
    </div>

    <p v-if="loading && !matrix" class="nw-meta">{{ l('loading') }}</p>

    <!-- updates -->
    <template v-else-if="tab === 'updates'">
      <div class="nw-panel">
        <header class="nw-panel-head">
          <div class="nw-row-main">
            <h2>{{ ready.length ? t('network.updatesReady', { n: ready.length, servers: affected }, ready.length) : l('upToDate') }}</h2>
            <span class="nw-meta">{{
              updates?.live ? (checked ? t('network.checkedAgo', { when: checked }) : l('newestCompatible')) : l('comparedInstalled')
            }}</span>
          </div>
          <template v-if="edit && ready.length">
            <label class="nw-restart">
              <span class="nw-meta">{{ l('policy') }}</span>
              <select v-model="restart" class="nw-select sm">
                <option v-for="v in ['none', 'restart', 'when-empty']" :key="v" :value="v">{{ l(v) }}</option>
              </select>
            </label>
            <Btn v-if="bundle" color="primary" @click="updateAll">{{ l('updateAll') }}</Btn>
          </template>
        </header>
        <ul v-if="ready.length" class="nw-rows nw-updates">
          <li v-for="u in ready" :key="key(u)" class="nw-update" :class="{ open: open.has(key(u)) }">
            <div class="nw-update-row">
              <button type="button" class="nw-expand" :aria-expanded="open.has(key(u))" :aria-label="u.name" @click="toggle(key(u))">
                <Icon name="chevron-right" />
              </button>
              <div class="nw-row-main nw-clickable" @click="toggle(key(u))">
                <span class="nw-row-title">
                  <span>{{ u.name }}</span>
                  <SoftwareIcon v-if="u.software" :software="u.software" :size="14" />
                </span>
                <span class="nw-meta">{{ u.source ? t('network.fromSourceShort', { source: sourceLabel(u.source) }) : l('sourceUnknown') }}</span>
              </div>
              <span class="nw-update-versions">
                <span class="nw-muted">{{ fromVersions(u).slice(0, 2).join(', ') }}<template v-if="fromVersions(u).length > 2">…</template></span>
                <span class="nw-arrow" aria-hidden="true">→</span>
                <strong>{{ u.latest }}</strong>
              </span>
              <span class="nw-update-count nw-meta">{{ t('network.serverCount', u.servers.length) }}</span>
              <Btn v-if="edit" class="sm" @click="update(u)">{{ u.live ? l('update') : l('updateEllipsis') }}</Btn>
            </div>
            <div v-if="open.has(key(u))" class="nw-update-detail">
              <p v-if="variantLine(u)" class="nw-meta">{{ variantLine(u) }}</p>
              <ul class="nw-update-servers">
                <li v-for="s in u.servers" :key="s.serverId">
                  <SoftwareIcon :software="members.get(s.serverId)?.software" :size="14" />
                  <span class="nw-ellipsis">{{ name(s.serverId) }}</span>
                  <span class="nw-meta">{{ s.from }} → {{ s.to }}</span>
                </li>
              </ul>
            </div>
          </li>
        </ul>
        <p v-else-if="!held.length" class="nw-empty">{{ l('pluginsCurrent') }}</p>
      </div>

      <details v-if="held.length" class="nw-panel nw-disclosure nw-held">
        <summary>{{ t('network.heldCount', held.reduce((n, u) => n + u.held.length, 0)) }}</summary>
        <ul class="nw-rows">
          <li v-for="u in held" :key="'h' + key(u)">
            <div class="nw-row-main">
              <span class="nw-row-title"><span>{{ u.name }}</span></span>
              <span v-for="h in u.held" :key="h.serverId" class="nw-meta">{{ name(h.serverId) }} · {{ h.from }} → {{ h.to }} · {{ reason(h) }}</span>
            </div>
            <button v-if="edit && pluginRowFor(u)" type="button" class="nw-link quiet" @click="act(pluginRowFor(u), 'plugin-upgrade')">{{ l('updateAnyway') }}</button>
          </li>
        </ul>
      </details>
    </template>

    <!-- all plugins -->
    <template v-else-if="tab === 'all'">
      <p v-if="preselect.length" class="nw-preselect nw-meta">
        {{ t('network.actingOn', preselect.length) }}
        <button type="button" class="nw-link" @click="preselect = []">{{ l('clear') }}</button>
      </p>
      <div class="nw-split">
        <section class="nw-panel">
          <div class="nw-filters nw-plugin-filters">
            <input v-model="search" class="nw-search" type="search" :placeholder="l('searchPlugins')" :aria-label="l('search')" />
            <select v-model="show" class="nw-select" :class="{ active: show !== 'all' }" :aria-label="l('show')">
              <option value="all">{{ l('allPlugins') }}</option>
              <option value="drift">{{ l('drift') }}</option>
              <option value="single">{{ l('onOneServer') }}</option>
            </select>
          </div>
          <ul class="nw-rows nw-plugin-list" role="listbox" :aria-label="l('plugins')">
            <li
              v-for="p in shown"
              :key="p.id"
              class="nw-clickable"
              role="option"
              data-shot="plugin-row"
              :aria-selected="p.id === selectedId"
              tabindex="0"
              @click="selectedId = p.id"
              @keydown.enter="selectedId = p.id"
            >
              <div class="nw-row-main">
                <span class="nw-row-title"><span>{{ p.name }}</span><span v-if="p.kind === 'mod'" class="nw-badge">{{ l('mod') }}</span></span>
              </div>
              <span v-if="p.drift" class="nw-badge warn">{{ t('network.versionCount', p.versions.length) }}</span>
              <span v-else class="nw-meta nw-plugin-version">{{ p.versions[0]?.version || '—' }}</span>
              <span class="nw-meta nw-plugin-count">{{ t('network.serverCount', p.count) }}</span>
            </li>
          </ul>
          <p v-if="!shown.length" class="nw-empty">{{ list.length ? l('noPluginMatches') : l('noPlugins') }}</p>
        </section>

        <component :is="narrow ? 'dialog' : 'section'" v-if="selected" ref="sheet" :class="narrow ? 'nw-sheet' : 'nw-panel nw-detail'" @close="selectedId = ''">
          <header :class="{ 'nw-panel-head': !narrow }">
            <div class="nw-row-main">
              <h2>{{ selected.name }}</h2>
              <span class="nw-meta">{{ t('network.onServers', { n: selected.count }, selected.count) }}<template v-if="selected.drift"> · {{ t('network.versionCount', selected.versions.length) }}</template></span>
            </div>
            <button v-if="narrow" type="button" class="nw-close" :aria-label="l('close')" @click="sheet.close()"><Icon name="close" /></button>
          </header>
          <div :class="narrow ? 'nw-sheet-body' : 'nw-panel-body nw-detail-body'">
            <div v-if="edit" class="nw-detail-actions">
              <Btn :color="selected.behind.length ? 'primary' : 'neutral'" data-shot="plugin-update" @click="act(selected, 'plugin-upgrade')">{{
                selected.behind.length ? t('network.updateOnN', selected.behind.length) : l('updateEllipsis')
              }}</Btn>
              <Btn data-shot="plugin-install" @click="act(selected, 'plugin-install')">{{ l('installOnEllipsis') }}</Btn>
              <Btn @click="act(selected, 'plugin-remove')">{{ l('removeFromEllipsis') }}</Btn>
            </div>
            <section v-if="selected.variants.length > 1">
              <h3 class="nw-section-title">{{ l('perSoftware') }}</h3>
              <ul class="nw-variants">
                <li v-for="v in selected.variants" :key="v.software">
                  <SoftwareIcon :software="v.software" :size="16" />
                  <span class="nw-variant-sw">{{ v.software }}</span>
                  <span class="nw-ellipsis">{{ v.file }}</span>
                  <span class="nw-meta" :title="v.versions.join(', ')">{{ v.versions[0] }}<template v-if="v.versions.length > 1"> +{{ v.versions.length - 1 }}</template></span>
                </li>
              </ul>
            </section>
            <section>
              <h3 class="nw-section-title">{{ l('versionsInUse') }}</h3>
              <ul class="nw-versions">
                <li v-for="v in selected.versions" :key="v.version">
                  <div class="nw-version-head">
                    <strong>{{ v.version || l('unknown') }}</strong>
                    <span v-if="v.version === selected.newest && selected.drift" class="nw-badge ok">{{ l('newestInstalled') }}</span>
                    <span class="nw-meta">{{ t('network.serverCount', v.count) }}</span>
                  </div>
                  <div class="nw-version-servers">
                    <span
                      v-for="i in selected.installs.filter((i) => (i.version || '') === v.version)"
                      :key="i.serverId"
                      class="nw-badge"
                      :title="i.file"
                      >{{ name(i.serverId) }}</span
                    >
                  </div>
                </li>
              </ul>
            </section>
          </div>
        </component>
      </div>
    </template>

    <!-- by server -->
    <section v-else class="nw-panel">
      <ul class="nw-rows">
        <li v-for="s in byServer" :key="s.serverId" class="nw-server-plugins" :class="{ open: expandedServer === s.serverId }">
          <button type="button" class="nw-server-toggle" :aria-expanded="expandedServer === s.serverId" @click="expandedServer = expandedServer === s.serverId ? '' : s.serverId">
            <Icon name="chevron-right" />
            <SoftwareIcon :software="s.software" :version="s.version" :size="16" />
            <span class="nw-row-title"><span>{{ s.name }}</span></span>
            <span class="nw-spacer" />
            <span v-if="s.behind" class="nw-badge warn">{{ t('network.behindCount', s.behind) }}</span>
            <span class="nw-meta">{{ t('network.pluginCount', s.plugins.length) }}</span>
          </button>
          <ul v-if="expandedServer === s.serverId" class="nw-server-plugin-list">
            <li v-for="p in s.plugins" :key="p.id">
              <button type="button" class="nw-link quiet" @click="(selectedId = p.id), (tab = 'all')">{{ p.name }}</button>
              <span class="nw-meta" :class="{ behind: p.behind }" :title="p.behind ? t('network.newerElsewhere', { version: p.newest }) : undefined">{{ p.version }}</span>
            </li>
            <li v-if="!s.plugins.length" class="nw-meta">{{ l('noPluginsOnServer') }}</li>
          </ul>
        </li>
      </ul>
    </section>
  </div>
  <PluginAction v-if="action" :key="action.plugin.id + action.operation" v-bind="action" @close="action = null" />
</template>
<style scoped lang="scss">
.nw-plugins {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.nw-restart {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: nowrap;
}
.nw-updates > li {
  display: block !important;
  padding: 0 !important;
}
.nw-update-row {
  display: grid;
  grid-template-columns: 28px minmax(0, 1fr) minmax(0, auto) 90px auto;
  align-items: center;
  gap: 12px;
  padding: 8px 16px 8px 8px;
  min-height: 52px;
  box-sizing: border-box;
}
.nw-expand {
  width: 28px;
  height: 28px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--fg-subtle);
  cursor: pointer;
  display: grid;
  place-items: center;
}
.nw-expand:hover {
  background: var(--surface-hover);
  color: var(--fg);
}
.nw-expand :deep(.icon::before) {
  display: block;
  transition: transform var(--duration-fast) var(--ease-standard);
}
.nw-update.open .nw-expand :deep(.icon::before) {
  transform: rotate(90deg);
}
.nw-update-versions {
  display: inline-flex;
  gap: 6px;
  align-items: baseline;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  justify-self: end;
}
.nw-update-versions strong {
  color: var(--fg);
  font-weight: var(--weight-semibold);
}
.nw-arrow {
  color: var(--fg-subtle);
}
.nw-update-count {
  text-align: right;
}
.nw-update-detail {
  padding: 0 16px 14px 48px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.nw-update-servers {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(300px, 100%), 1fr));
  gap: 4px 24px;
}
.nw-update-servers li {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-sm);
  min-width: 0;
}
.nw-update-servers .nw-meta {
  margin-left: auto;
  flex: none;
}
.nw-held > summary {
  font-size: var(--text-sm);
}
.nw-held .nw-rows {
  border-top: 1px solid var(--border);
}
.nw-held .nw-row-main {
  gap: 4px;
}
.nw-preselect {
  display: flex;
  gap: 10px;
}
.nw-filters.nw-plugin-filters {
  padding: 12px;
  border-bottom: 1px solid var(--border);
  flex-wrap: nowrap;
}
.nw-plugin-filters .nw-search {
  flex: 1;
}
.nw-plugin-list > li {
  min-height: 42px;
  padding-top: 8px;
  padding-bottom: 8px;
}
.nw-plugin-list > li:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: -2px;
}
.nw-plugin-version {
  min-width: 70px;
  text-align: right;
}
.nw-plugin-count {
  min-width: 78px;
  text-align: right;
}
.nw-detail h2,
dialog h2 {
  font-size: var(--text-md);
  font-weight: var(--weight-semibold);
  color: var(--fg);
  margin: 0;
}
.nw-detail-body {
  display: flex;
  flex-direction: column;
  gap: 20px;
}
.nw-detail-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.nw-variants,
.nw-versions {
  list-style: none;
  margin: 8px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.nw-variants li {
  display: grid;
  grid-template-columns: 16px 72px minmax(0, 1fr) auto;
  white-space: nowrap;
  gap: 8px;
  align-items: center;
  font-size: var(--text-sm);
}
.nw-variant-sw {
  text-transform: capitalize;
  color: var(--fg-muted);
}
.nw-version-head {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-bottom: 6px;
}
.nw-version-head strong {
  color: var(--fg);
  font-variant-numeric: tabular-nums;
}
.nw-version-head .nw-meta {
  margin-left: auto;
}
.nw-version-servers {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}
.nw-server-plugins {
  display: block !important;
  padding: 0 !important;
}
.nw-server-toggle {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 10px 16px 10px 10px;
  min-height: 44px;
  border: 0;
  background: none;
  font: inherit;
  color: var(--fg);
  cursor: pointer;
  text-align: left;
}
.nw-server-toggle:hover {
  background: var(--surface-hover);
}
.nw-server-toggle :deep(.icon::before) {
  display: block;
  color: var(--fg-subtle);
  transition: transform var(--duration-fast) var(--ease-standard);
}
.nw-server-plugins.open .nw-server-toggle :deep(.icon::before) {
  transform: rotate(90deg);
}
.nw-server-plugin-list {
  list-style: none;
  margin: 0;
  padding: 0 16px 14px 62px;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(240px, 100%), 1fr));
  gap: 6px 24px;
}
.nw-server-plugin-list li {
  display: flex;
  justify-content: space-between;
  gap: 8px;
  font-size: var(--text-sm);
}
.behind {
  color: var(--warning);
}
@media (max-width: 720px) {
  .nw-update-row {
    grid-template-columns: 28px minmax(0, 1fr) auto;
    grid-template-areas:
      'chev main btn'
      'chev ver btn';
    row-gap: 2px;
  }
  .nw-expand {
    grid-area: chev;
  }
  .nw-update-row .nw-row-main {
    grid-area: main;
  }
  .nw-update-versions {
    grid-area: ver;
    justify-self: start;
    font-size: var(--text-sm);
  }
  .nw-update-count {
    display: none;
  }
  .nw-update-row :deep(.button) {
    grid-area: btn;
  }
  .nw-update-detail {
    padding-left: 16px;
  }
  .nw-server-plugin-list {
    padding-left: 16px;
  }
  .nw-plugin-count {
    display: none;
  }
  .nw-panel-head .nw-restart {
    order: 3;
  }
}
</style>
