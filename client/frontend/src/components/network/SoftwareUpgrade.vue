<script setup>
// Software upgrades in two panes: pick servers by software and version on the
// left, pick the target on the right, then review the plan.
import { computed, inject, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Toggle from '@/components/ui/Toggle.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { latestCatalogVersion, split } from '@/utils/network'
import { versionSpread } from '@/utils/networkView'
import { upgradeRequest, upgradeSummary } from '@/utils/networkUpgrade'

const { rows, overview, l, edit, net, run, plan, preview } = inject('network')
const { t } = useI18n()
const route = useRoute()

const SOFTWARE = ['paper', 'purpur', 'folia', 'spigot', 'vanilla', 'fabric', 'forge', 'neoforge', 'velocity', 'bungeecord', 'waterfall', 'nanolimbo']
const chosen = ref(split(route.query.servers || '').filter((id) => rows.value.some((r) => r.serverId === id)))
const open = ref(new Set())
const groups = computed(() =>
  versionSpread(rows.value).map((s) => ({
    ...s,
    versions: s.versions.map((v) => ({
      ...v,
      servers: rows.value.filter((r) => r.software === s.software && (r.version || '') === v.version)
    }))
  }))
)
const selection = computed(() => rows.value.filter((r) => chosen.value.includes(r.serverId)))
const selectedSoftware = computed(() => [...new Set(selection.value.map((r) => r.software))])

// one software per upgrade: picking servers of another software starts over
function pick(ids) {
  const software = new Set(rows.value.filter((r) => ids.includes(r.serverId)).map((r) => r.software))
  const keep = chosen.value.filter((id) => software.has(rows.value.find((r) => r.serverId === id)?.software))
  chosen.value = [...new Set([...keep, ...ids])]
}
function toggleIds(ids) {
  const all = ids.every((id) => chosen.value.includes(id))
  if (all) chosen.value = chosen.value.filter((id) => !ids.includes(id))
  else pick(ids)
}
const state = (ids) => {
  const n = ids.filter((id) => chosen.value.includes(id)).length
  return n === 0 ? false : n === ids.length ? true : 'mixed'
}
const idsOf = (list) => list.map((r) => r.serverId)
function expand(key) {
  const next = new Set(open.value)
  next.has(key) ? next.delete(key) : next.add(key)
  open.value = next
}
function byGroup(name) {
  const g = overview.value.groups?.find((g) => g.name === name)
  if (g) pick((g.servers || []).filter((id) => rows.value.some((r) => r.serverId === id)))
}

// target
const target = ref({ software: '', version: '', build: '' })
const versions = ref([]),
  builds = ref([]),
  backup = ref(false),
  restart = ref('none'),
  artifact = ref(''),
  progress = ref(null),
  jarInput = ref()
watch(
  selectedSoftware,
  (list) => {
    if (list.length === 1 && list[0] !== target.value.software) target.value.software = list[0]
  },
  { immediate: true }
)
watch(
  () => target.value.software,
  (type) => {
    target.value.version = ''
    versions.value = []
    if (!type || !edit) return
    run(async () => {
      const v = await net.getSoftwareVersions(type)
      if (type === target.value.software) {
        versions.value = v?.versions || v || []
        target.value.version = versionId(latestCatalogVersion(versions.value)) || ''
      }
    })
  },
  { immediate: true }
)
watch(
  () => target.value.version,
  (v) => {
    builds.value = []
    target.value.build = ''
    if (!v) return
    run(async () => {
      const b = await net.getSoftwareBuilds(target.value.software, v)
      if (v === target.value.version) builds.value = b?.builds || b || []
    })
  }
)
const versionId = (v) => (v == null ? '' : v.id || v.version || v)
const buildId = (b) => String(b.build || b.id || b)
function upload(file) {
  if (!file) return
  preview(l('upload'), { name: file.name, size: file.size }, async () => {
    progress.value = 0
    try {
      artifact.value = (
        await net.uploadArtifact(file, (e) => {
          progress.value = Math.round((e.loaded * 100) / file.size)
        })
      ).sha256
    } finally {
      progress.value = null
    }
  })
}
const summary = computed(() => upgradeSummary(selection.value, target.value, artifact.value))
const ready = computed(() => chosen.value.length && (artifact.value || target.value.version))
function submit() {
  plan(
    'software-upgrade',
    upgradeRequest({ servers: chosen.value, target: target.value, artifact: artifact.value, backup: backup.value, restart: restart.value })
  )
}
</script>
<template>
  <div class="nw-split nw-upgrade">
    <section class="nw-panel">
      <header class="nw-panel-head">
        <h2>{{ l('chooseServersStep') }}</h2>
        <span class="nw-spacer" />
        <select v-if="overview.groups?.length" class="nw-select sm" :aria-label="l('selectGroup')" @change="byGroup($event.target.value); $event.target.value = ''">
          <option value="">{{ l('selectGroup') }}</option>
          <option v-for="g in overview.groups" :key="g.name" :value="g.name">{{ g.display || g.name }}</option>
        </select>
        <button v-if="chosen.length" type="button" class="nw-link quiet" @click="chosen = []">{{ l('clear') }}</button>
      </header>
      <div v-for="s in groups" :key="s.software" class="nw-sw-group">
        <div class="nw-sw-head">
          <input
            type="checkbox"
            :checked="state(idsOf(s.versions.flatMap((v) => v.servers))) === true"
            :indeterminate.prop="state(idsOf(s.versions.flatMap((v) => v.servers))) === 'mixed'"
            :aria-label="s.software"
            :disabled="!edit"
            @change="toggleIds(idsOf(s.versions.flatMap((v) => v.servers)))"
          />
          <SoftwareIcon :software="s.software" :size="18" />
          <span class="nw-sw-title">{{ s.software }}</span>
          <span class="nw-meta">{{ t('network.serverCount', s.total) }}</span>
          <span v-if="s.drift" class="nw-badge warn">{{ t('network.versionCount', s.versions.length) }}</span>
        </div>
        <ul class="nw-rows nw-version-rows">
          <li v-for="v in s.versions" :key="v.version" :class="{ open: open.has(s.software + v.version) }">
            <div class="nw-version-row">
              <input
                type="checkbox"
                :checked="state(idsOf(v.servers)) === true"
                :indeterminate.prop="state(idsOf(v.servers)) === 'mixed'"
                :aria-label="s.software + ' ' + v.version"
                :disabled="!edit"
                data-shot="version-group"
                @change="toggleIds(idsOf(v.servers))"
              />
              <button type="button" class="nw-version-toggle" :aria-expanded="open.has(s.software + v.version)" @click="expand(s.software + v.version)">
                <span class="nw-version-name">{{ v.version || l('unknown') }}</span>
                <span class="nw-meta nw-ellipsis">{{ v.servers.map((r) => r.name).join(', ') }}</span>
                <span class="nw-spacer" />
                <span class="nw-meta">{{ v.count }}</span>
                <Icon name="chevron-right" />
              </button>
            </div>
            <ul v-if="open.has(s.software + v.version)" class="nw-version-servers">
              <li v-for="r in v.servers" :key="r.serverId">
                <label>
                  <input v-model="chosen" type="checkbox" :value="r.serverId" :disabled="!edit" @change="pick(chosen.includes(r.serverId) ? [r.serverId] : [])" />
                  <span class="nw-dot" :class="{ up: r.running }" />
                  <span class="nw-ellipsis">{{ r.name }}</span>
                  <span class="nw-meta">{{ r.nodeName }}</span>
                </label>
              </li>
            </ul>
          </li>
        </ul>
      </div>
    </section>

    <section class="nw-panel nw-detail nw-target">
      <header class="nw-panel-head">
        <h2>{{ l('targetStep') }}</h2>
      </header>
      <div class="nw-panel-body nw-target-body">
        <p v-if="!chosen.length" class="nw-meta">{{ l('pickServersFirst') }}</p>
        <template v-else>
          <div class="nw-target-summary">
            <strong>{{ t('network.upgradeCount', { n: chosen.length, software: selectedSoftware.join(', ') }, chosen.length) }}</strong>
            <span class="nw-meta">{{ summary.from }}</span>
          </div>
          <div class="nw-form-grid nw-target-fields">
            <label class="nw-field">
              <span>{{ l('software') }}</span>
              <select v-model="target.software" :disabled="!!artifact || !edit">
                <option v-for="s in SOFTWARE" :key="s" :value="s">{{ s }}</option>
              </select>
            </label>
            <label class="nw-field">
              <span>{{ l('version') }}</span>
              <select v-model="target.version" :disabled="!!artifact || !versions.length || !edit">
                <option v-if="!versions.length" value="">{{ l('loading') }}</option>
                <option v-for="v in versions" :key="versionId(v)" :value="versionId(v)">{{ v.version || v.name || v }}</option>
              </select>
            </label>
            <label class="nw-field">
              <span>{{ l('build') }}</span>
              <select v-model="target.build" :disabled="!!artifact || !edit">
                <option value="">{{ l('newestBuild') }}</option>
                <option v-for="b in builds" :key="buildId(b)" :value="buildId(b)">{{ buildId(b) }}</option>
              </select>
            </label>
          </div>
          <details class="nw-disclosure nw-jar" :open="!!artifact">
            <summary>{{ artifact ? l('uploadedJar') + ' · ' + artifact.slice(0, 8) : l('useOwnJar') }}</summary>
            <div class="nw-jar-body">
              <input ref="jarInput" type="file" accept=".jar" hidden @change="upload($event.target.files[0]); $event.target.value = ''" />
              <Btn :disabled="progress != null || !edit" @click="jarInput.click()">{{ l('chooseJar') }}</Btn>
              <progress v-if="progress != null" :value="progress" max="100" />
              <button v-if="artifact" type="button" class="nw-link" @click="artifact = ''">{{ l('clear') }}</button>
            </div>
          </details>
          <Toggle v-model="backup" :label="l('backupFirst')" :hint="l('backupHint')" :disabled="!edit" />
          <label class="nw-field">
            <span>{{ l('policy') }}</span>
            <select v-model="restart" :disabled="!edit">
              <option v-for="v in ['none', 'restart', 'when-empty']" :key="v" :value="v">{{ l(v) }}</option>
            </select>
          </label>
          <p v-if="summary.to" class="nw-target-line">
            <span class="nw-meta">{{ l('afterUpgrade') }}</span> <strong>{{ summary.to }}</strong>
          </p>
          <Btn v-if="edit" color="primary" :disabled="!ready" @click="submit">{{ l('review') }}</Btn>
        </template>
      </div>
    </section>
  </div>
</template>
<style scoped lang="scss">
.nw-sw-group + .nw-sw-group {
  border-top: 1px solid var(--border);
}
.nw-panel-head + .nw-sw-group {
  border-top: 1px solid var(--border);
}
.nw-sw-head {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 16px 6px;
}
.nw-sw-title {
  font-weight: var(--weight-semibold);
  color: var(--fg);
  text-transform: capitalize;
}
.nw-version-rows {
  padding-bottom: 6px !important;
}
.nw-version-rows > li {
  display: block !important;
  padding: 0 !important;
  min-height: 0 !important;
  border: 0 !important;
}
.nw-version-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 16px 0 42px;
}
.nw-version-toggle {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 8px 8px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--fg);
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.nw-version-toggle:hover {
  background: var(--surface-hover);
}
.nw-version-name {
  flex: none;
  min-width: 64px;
  font-weight: var(--weight-medium);
  font-variant-numeric: tabular-nums;
}
.nw-version-toggle :deep(.icon::before) {
  display: block;
  color: var(--fg-subtle);
  transition: transform var(--duration-fast) var(--ease-standard);
}
li.open .nw-version-toggle :deep(.icon::before) {
  transform: rotate(90deg);
}
.nw-version-servers {
  list-style: none;
  margin: 0 0 6px;
  padding: 0 16px 0 68px;
}
.nw-version-servers label {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
  font-size: var(--text-sm);
  flex-wrap: nowrap;
  min-width: 0;
}
.nw-version-servers .nw-meta {
  margin-left: auto;
}
.nw-target-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.nw-target-summary {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.nw-target-summary strong {
  color: var(--fg);
  font-size: var(--text-md);
}
.nw-target-fields {
  grid-template-columns: 1fr 1fr;
}
.nw-target-fields .nw-field:first-child {
  grid-column: 1 / -1;
}
.nw-field select {
  text-transform: none;
}
.nw-jar {
  border: 1px solid var(--border);
  border-radius: var(--radius-md);
}
.nw-jar > summary {
  padding: 10px 12px !important;
  font-size: var(--text-sm);
}
.nw-jar-body {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 12px 12px;
}
.nw-target-line {
  color: var(--fg);
}
.nw-target :deep(.switch-wrapper) {
  margin: 0;
}
@media (max-width: 600px) {
  .nw-version-row {
    padding-left: 16px;
  }
  .nw-version-toggle .nw-ellipsis {
    display: none;
  }
  .nw-version-servers {
    padding-left: 42px;
  }
}
</style>
