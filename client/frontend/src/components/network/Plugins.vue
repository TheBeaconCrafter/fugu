<script setup>
// Plugins across the network. Updates come first (GET /plugins/updates):
// what can be updated, to which version, on which servers, one plan each or
// all in one. Held updates and plugins without a source sit below, quiet.
// "All plugins" lists every plugin once with a detail panel; "By server" is
// the per-server view.
import { computed, inject, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import PluginAction from './PluginAction.vue'
import SourceDialog from './SourceDialog.vue'
import { split } from '@/utils/network'
import { filterPlugins, pluginList, serverPlugins } from '@/utils/networkPlugins'
import { allRequest, groupRequest, groupUpdates, majorRequest, sourceLabel, sourceText, sourcesBySoftware } from '@/utils/networkPluginUpdates'
import { formatRelativeTime } from '@/utils/format'

const { net, rows, l, edit, run, plan, name } = inject('network')
const { t, locale } = useI18n()
const route = useRoute()

const tab = ref(route.query.show || route.query.servers ? 'all' : 'updates')
// the last answers show at once while the page loads again
const matrix = ref(net.cached('getPlugins')),
  updates = ref(net.cached('getPluginUpdates')),
  registry = ref(net.cached('getPluginRegistry') || []),
  mappings = ref(net.cached('getPluginMappings') || []),
  loading = ref(true),
  checking = ref(true),
  restart = ref('none'),
  open = ref(new Set()),
  search = ref(''),
  show = ref(route.query.show === 'drift' ? 'drift' : route.query.servers ? 'selected' : 'all'),
  selectedId = ref(''),
  action = ref(null),
  source = ref(null),
  preselect = ref(split(route.query.servers || '')),
  expandedServer = ref('')

const list = computed(() => pluginList(matrix.value, rows.value))
const shown = computed(() => filterPlugins(list.value, { search: search.value, show: show.value, servers: preselect.value }))
// clearing the selection drops its filter too
watch(preselect, (v) => {
  if (!v.length && show.value === 'selected') show.value = 'all'
})
const selected = computed(() => list.value.find((p) => p.id === selectedId.value))
const byServer = computed(() => serverPlugins(list.value, rows.value))
const grouped = computed(() => groupUpdates(updates.value))
const ready = computed(() => grouped.value.ready)
// servers whose plugins could not be read (their daemon was starting or unreachable)
const unchecked = computed(() => updates.value?.unchecked || [])
const members = computed(() => new Map(rows.value.map((r) => [r.serverId, r])))

// while servers could not be checked (their daemon was starting), look again a few times
const RECHECK_MS = 5000,
  RECHECKS = 6
let recheckTimer,
  rechecks = 0
async function loadUpdates(again = false) {
  clearTimeout(recheckTimer)
  if (!again) rechecks = 0
  checking.value = true
  await run(async () => {
    updates.value = await net.getPluginUpdates()
  })
  checking.value = false
  if (unchecked.value.length && rechecks < RECHECKS) {
    rechecks++
    recheckTimer = setTimeout(() => loadUpdates(true), RECHECK_MS)
  }
}
onUnmounted(() => clearTimeout(recheckTimer))
async function loadSources() {
  await run(async () => {
    const [r, m] = await Promise.all([net.getPluginRegistry(), net.getPluginMappings()])
    registry.value = r || []
    mappings.value = m || []
  })
}
async function load() {
  loading.value = true
  await run(async () => {
    matrix.value = await net.getPlugins()
  })
  loading.value = false
}
onMounted(() => {
  load()
  loadUpdates()
  loadSources()
})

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
const key = (g) => g.logical || g.plugin
const versionText = (v) => v?.version || v?.number || ''

const update = (g) => plan('plugin-update', groupRequest(g, restart.value))
const updateAll = () => plan('plugin-update', allRequest(ready.value, restart.value))
const allowMajor = (item) => plan('plugin-update', majorRequest(item, restart.value))
function act(plugin, operation) {
  const servers = preselect.value.length
    ? preselect.value.filter((id) => (operation === 'plugin-install' ? !plugin.servers.includes(id) : plugin.servers.includes(id)))
    : null
  sheet.value?.close?.()
  action.value = { plugin, operation, servers }
}

// "Change source" / "Find source": the servers that have the plugin
function changeSource({ plugin, name: display, logical, items }) {
  sheet.value?.close?.()
  const installs = items || list.value.find((p) => p.id === plugin)?.installs || []
  source.value = {
    plugin,
    name: display,
    logical: logical || '',
    servers: installs.map((i) => ({ serverId: i.serverId, software: i.software || members.value.get(i.serverId)?.software, installed: i.installed || i.version }))
  }
}
function sourceSaved() {
  loadSources()
  loadUpdates()
}

// the selected plugin's updates and where each of its softwares updates from
const selectedUpdate = computed(() => selected.value && ready.value.find((g) => g.plugin === selected.value.id))
const selectedItem = computed(() => selected.value && (updates.value?.items || []).find((i) => i.plugin === selected.value.id))
const selectedSources = computed(() =>
  selected.value
    ? sourcesBySoftware({
        plugin: selected.value.id,
        logical: selectedItem.value?.logical,
        softwares: selected.value.variants.map((v) => v.software),
        registry: registry.value,
        mappings: mappings.value
      })
    : []
)
const selectedStatus = computed(() => {
  const items = (updates.value?.items || []).filter((i) => i.plugin === selected.value?.id)
  if (!items.length) return ''
  if (items.some((i) => i.status === 'held')) return l('heldMajor')
  if (items.every((i) => i.status === 'current')) return l('pluginCurrent')
  return ''
})
const variantFor = (software) => selected.value?.variants.find((v) => v.software === software)
const byLabel = (by) => (by === 'remembered' ? l('remembered') : by === 'known' ? l('registry') : '')
const checked = computed(() => (updates.value?.checkedAt ? formatRelativeTime(updates.value.checkedAt, locale.value) : ''))
const heldCount = computed(() => grouped.value.held.length)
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

    <!-- updates -->
    <template v-if="tab === 'updates'">
      <div class="nw-panel">
        <header class="nw-panel-head">
          <div class="nw-row-main">
            <h2>
              {{
                checking && !updates
                  ? l('checkingUpdates')
                  : ready.length
                    ? t('network.updatesReady', { n: ready.length, servers: grouped.servers }, ready.length)
                    : unchecked.length
                      ? t('network.uncheckedServers', unchecked.length)
                      : l('upToDate')
              }}
            </h2>
            <span class="nw-meta">{{ checking && updates ? l('checkingUpdates') : checked ? t('network.checkedAgo', { when: checked }) : l('newestCompatible') }}</span>
          </div>
          <template v-if="edit && ready.length">
            <label class="nw-restart">
              <span class="nw-meta">{{ l('policy') }}</span>
              <select v-model="restart" class="nw-select sm">
                <option v-for="v in ['none', 'restart', 'when-empty']" :key="v" :value="v">{{ l(v) }}</option>
              </select>
            </label>
            <Btn color="primary" data-shot="update-all" @click="updateAll">{{ l('updateAll') }}</Btn>
          </template>
        </header>
        <ul v-if="ready.length" class="nw-rows nw-updates">
          <li v-for="g in ready" :key="key(g)" class="nw-update" :class="{ open: open.has(key(g)) }">
            <div class="nw-update-row">
              <button type="button" class="nw-expand" :aria-expanded="open.has(key(g))" :aria-label="g.name" @click="toggle(key(g))">
                <Icon name="chevron-right" />
              </button>
              <div class="nw-row-main nw-clickable" @click="toggle(key(g))">
                <span class="nw-row-title"><span>{{ g.name }}</span></span>
                <span class="nw-meta nw-ellipsis">{{ sourceLabel(g.source?.source) }}<template v-if="g.search"> · {{ l('matchedByName') }}</template></span>
              </div>
              <span class="nw-update-versions">
                <span class="nw-muted">{{ g.from.slice(0, 2).join(', ') }}<template v-if="g.from.length > 2">…</template></span>
                <span class="nw-arrow" aria-hidden="true">→</span>
                <strong>{{ g.to }}</strong>
              </span>
              <span class="nw-update-count nw-meta">{{ t('network.serverCount', g.items.length) }}</span>
              <Btn v-if="edit" class="sm" data-shot="update-one" @click="update(g)">{{ l('update') }}</Btn>
            </div>
            <div v-if="open.has(key(g))" class="nw-update-detail">
              <ul class="nw-update-servers">
                <li v-for="i in g.items" :key="i.serverId">
                  <SoftwareIcon :software="i.software || members.get(i.serverId)?.software" :size="14" />
                  <span class="nw-ellipsis">{{ i.server || name(i.serverId) }}</span>
                  <span class="nw-meta">{{ i.installed }} → {{ versionText(i.target) }}</span>
                </li>
              </ul>
              <p class="nw-update-source nw-meta">
                <span class="nw-ellipsis">{{ t('network.updatesFrom', { source: sourceText(g.source) }) }}</span>
                <button type="button" class="nw-link" data-shot="change-source" @click="changeSource(g)">{{ l('changeSource') }}</button>
              </p>
            </div>
          </li>
        </ul>
        <p v-else-if="checking && !updates" class="nw-empty">{{ l('checkingHint') }}</p>
        <p v-else-if="!heldCount && !grouped.sources.length && !unchecked.length" class="nw-empty">{{ l('pluginsCurrent') }}</p>
        <ul v-if="unchecked.length" class="nw-rows" data-shot="unchecked">
          <li v-for="u in unchecked" :key="u.serverId" class="nw-held-row">
            <div class="nw-row-main">
              <span class="nw-row-title">
                <span>{{ u.server || name(u.serverId) }}</span>
                <span class="nw-meta nw-ellipsis">{{ l('uncheckedHint') }}</span>
              </span>
              <span class="nw-meta nw-ellipsis" :title="u.message">{{ u.message }}</span>
            </div>
          </li>
        </ul>
      </div>

      <details v-if="heldCount" class="nw-panel nw-disclosure nw-held" data-shot="held">
        <summary>{{ t('network.heldCount', heldCount) }}</summary>
        <ul class="nw-rows">
          <li v-for="h in grouped.held" :key="h.plugin + h.serverId" class="nw-held-row">
            <div class="nw-row-main">
              <span class="nw-row-title">
                <span>{{ h.name || h.plugin }}</span>
                <span class="nw-meta nw-ellipsis">{{ h.server || name(h.serverId) }}</span>
              </span>
              <span class="nw-meta">{{ h.major && versionText(h.latest) ? t('network.heldMajorTo', { version: versionText(h.latest) }) : h.message || l('heldMajor') }}</span>
            </div>
            <span class="nw-update-versions">
              <span class="nw-muted">{{ h.installed }}</span>
              <span class="nw-arrow" aria-hidden="true">→</span>
              <strong>{{ versionText(h.latest) }}</strong>
            </span>
            <button v-if="edit" type="button" class="nw-link quiet" data-shot="allow-major" @click="allowMajor(h)">{{ l('allowMajor') }}</button>
          </li>
        </ul>
      </details>

      <details v-if="grouped.sources.length || grouped.other.length" class="nw-panel nw-disclosure nw-held">
        <summary>{{ t('network.notUpdatable', grouped.sources.length + grouped.other.length) }}</summary>
        <ul class="nw-rows">
          <li v-for="s in grouped.sources" :key="'s' + s.plugin" class="nw-held-row">
            <div class="nw-row-main">
              <span class="nw-row-title"><span>{{ s.name }}</span></span>
              <span class="nw-meta nw-ellipsis">{{ l(s.status === 'unknown' ? 'versionUnknown' : 'noSourceYet') }} · {{ s.items.map((i) => i.server || name(i.serverId)).join(', ') }}</span>
            </div>
            <button v-if="edit" type="button" class="nw-link quiet" @click="changeSource(s)">{{ l('findSource') }}</button>
          </li>
          <li v-for="o in grouped.other" :key="'o' + o.plugin + o.serverId" class="nw-held-row">
            <div class="nw-row-main">
              <span class="nw-row-title">
                <span>{{ o.name || o.plugin }}</span>
                <span class="nw-meta nw-ellipsis">{{ o.server || name(o.serverId) }}</span>
              </span>
              <span class="nw-meta">{{ o.message || l(o.status === 'none' ? 'noCompatibleRelease' : 'failed') }}</span>
            </div>
          </li>
        </ul>
      </details>
    </template>

    <p v-else-if="loading && !matrix" class="nw-meta">{{ l('loading') }}</p>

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
              <option v-if="preselect.length" value="selected">{{ t('network.onSelectedServers', preselect.length) }}</option>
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
              <Btn v-if="selectedUpdate" color="primary" data-shot="plugin-update" @click="update(selectedUpdate)">{{
                t('network.updateOnN', selectedUpdate.items.length)
              }}</Btn>
              <Btn data-shot="plugin-install" @click="act(selected, 'plugin-install')">{{ l('installOnEllipsis') }}</Btn>
              <Btn @click="act(selected, 'plugin-remove')">{{ l('removeFromEllipsis') }}</Btn>
            </div>
            <p v-if="!selectedUpdate && selectedStatus" class="nw-meta">{{ selectedStatus }}</p>
            <section>
              <div class="nw-detail-sub">
                <h3 class="nw-section-title">{{ l('perSoftware') }}</h3>
                <button v-if="edit" type="button" class="nw-link" @click="changeSource({ plugin: selected.id, name: selected.name, logical: selectedItem?.logical })">{{ l('changeSource') }}</button>
              </div>
              <ul class="nw-variants">
                <li v-for="s in selectedSources" :key="s.software">
                  <SoftwareIcon :software="s.software" :size="16" />
                  <span class="nw-variant-sw">{{ s.software }}</span>
                  <span class="nw-variant-main">
                    <span class="nw-ellipsis">{{ variantFor(s.software)?.file || selected.name }} <span class="nw-meta">{{ variantFor(s.software)?.versions[0] }}</span></span>
                    <span class="nw-meta nw-ellipsis" :title="s.asset || s.note">
                      <template v-if="s.by !== 'none'">{{ t('network.updatesFrom', { source: sourceText(s) }) }}<template v-if="s.asset"> · {{ s.asset }}</template></template>
                      <template v-else>{{ s.note || l('noSourceYet') }}</template>
                    </span>
                  </span>
                  <span v-if="byLabel(s.by)" class="nw-badge" :class="{ accent: s.by === 'remembered' }">{{ byLabel(s.by) }}</span>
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
  <SourceDialog v-if="source" :key="source.plugin" v-bind="source" :mappings="mappings" @close="source = null" @saved="sourceSaved" />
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
  gap: 2px;
}
.nw-held-row {
  gap: 16px;
}
.nw-held-row .nw-row-title {
  gap: 10px;
  min-width: 0;
}
.nw-held-row > .nw-link {
  flex: none;
}
.nw-update-source {
  display: flex;
  align-items: baseline;
  gap: 12px;
  margin: 2px 0 0;
  min-width: 0;
}
.nw-detail-sub {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
}
.nw-variant-main {
  display: flex;
  flex-direction: column;
  min-width: 0;
  white-space: nowrap;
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
  .nw-held-row {
    flex-wrap: wrap;
    row-gap: 4px;
  }
  .nw-held-row .nw-row-main {
    flex-basis: 100%;
  }
  .nw-held-row > .nw-link {
    margin-left: auto;
  }
}
</style>
