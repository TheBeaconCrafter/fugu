<script setup>
// Access: a proxy status strip, then one row per server name (mode,
// permission, groups) and one "Review changes" for every edited row.
import { computed, inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import { firstLine } from '@/utils/networkView'
import { accessBatch, accessRows, errorCause, isEdited, proxyHealth, resetRow } from '@/utils/networkAccess'

const { net, run, plan, edit, l } = inject('network')
const { t } = useI18n()
const view = ref()
const search = ref('')
onMounted(() =>
  run(async () => {
    const data = await net.getAccess()
    view.value = { ...data, entries: accessRows(Array.isArray(data) ? data : data.entries || []) }
  })
)
const rows = computed(() => {
  const q = search.value.trim().toLowerCase()
  return (view.value?.entries || []).filter((r) => !q || r.name.toLowerCase().includes(q))
})
const edited = computed(() => (view.value?.entries || []).filter(isEdited))
const proxies = computed(() =>
  (view.value?.proxies || []).map((p) => ({ ...p, health: proxyHealth(p), cause: p.error && firstLine(errorCause(p.error), 80) }))
)
function addGroup(row, select) {
  if (select.value) row.groups.push(select.value)
  select.value = ''
}
const resetAll = () => edited.value.forEach(resetRow)
const review = () => plan('access-apply', accessBatch(view.value.entries))
</script>
<template>
  <template v-if="view">
    <section v-if="proxies.length" class="nw-panel nw-access-proxies" :aria-label="l('proxies')">
      <div v-for="p in proxies" :key="p.serverId" class="nw-access-proxy">
        <div class="nw-access-proxy-line">
          <span class="nw-dot" :class="{ up: p.health.level === 'ok', warn: p.health.level === 'warn', error: p.health.level === 'error' }" />
          <strong class="nw-ellipsis">{{ p.name }}</strong>
          <span class="nw-meta" :class="{ 'nw-access-error': p.health.level === 'error' }">
            {{ l(p.health.key) }}<template v-if="p.cause">: {{ p.cause }}</template>
          </span>
          <span v-if="p.serverId === view.luckpermsProxy && p.luckpermsReadable" class="nw-meta nw-ellipsis nw-access-source">
            {{ [p.luckpermsSource || p.luckperms, p.luckpermsContext].filter(Boolean).join(' · ') }}
          </span>
        </div>
        <details v-if="p.error || p.notes?.length || (!p.running && /sql|maria|h2|mongo/i.test(p.luckperms || ''))" class="nw-disclosure nw-access-details">
          <summary>{{ l('details') }}</summary>
          <p v-if="!p.running">{{ l('startProxy') }}</p>
          <p v-if="p.error" class="nw-access-raw">{{ p.error }}</p>
          <p v-for="note in p.notes" :key="note">{{ note }}</p>
        </details>
      </div>
      <p v-for="note in view.notes" :key="note" class="nw-meta nw-access-note">{{ note }}</p>
    </section>

    <section v-if="view.entries.length" class="nw-panel">
      <header class="nw-panel-head">
        <h2>{{ l('servers') }}</h2>
        <span class="nw-count">{{ view.entries.length }}</span>
        <span class="nw-spacer" />
        <input v-model="search" type="search" class="nw-search nw-access-search" :placeholder="l('searchServers')" :aria-label="l('searchServers')" />
      </header>
      <ul class="nw-access-rows">
        <li v-for="r in rows" :key="r.name" :class="{ edited: isEdited(r) }">
          <div class="nw-access-name">
            <strong class="nw-ellipsis" :title="r.name">{{ r.name }}</strong>
            <span v-if="Object.keys(r.rules || {}).length" class="nw-badge warn" :title="l('differentRules')">{{ l('perProxy') }}</span>
          </div>
          <select v-model="r.rule" class="nw-select" :disabled="!edit" :aria-label="l('rule') + ' ' + r.name" data-shot="access-mode">
            <option value="default">{{ l('proxyDefault') }}</option>
            <option value="open">{{ l('openShort') }}</option>
            <option value="permission">{{ l('permission') }}</option>
          </select>
          <div class="nw-access-detail">
            <template v-if="r.rule === 'permission'">
              <input
                v-model="r.override"
                class="nw-access-perm"
                :disabled="!edit"
                :aria-label="l('permission') + ' ' + r.name"
                :placeholder="r.permission || 'beaconlabs.server.' + r.name"
                spellcheck="false"
              />
              <div v-if="r.groupsKnown" class="nw-access-groups">
                <span v-for="(g, i) in r.groups" :key="g" class="nw-tag">
                  {{ g }}
                  <button v-if="edit" type="button" class="nw-tag-x" :aria-label="t('network.removeGroup', { group: g })" @click="r.groups.splice(i, 1)">×</button>
                </span>
                <select
                  v-if="edit && view.luckpermsGroups?.length"
                  class="nw-select sm nw-access-add"
                  :aria-label="l('grantGroup') + ' ' + r.name"
                  @change="addGroup(r, $event.target)"
                >
                  <option value="">+ {{ l('grantGroup') }}</option>
                  <option v-for="g in view.luckpermsGroups.filter((g) => !r.groups.includes(g))" :key="g" :value="g">{{ g }}</option>
                </select>
                <details v-if="r.inheritedGroups?.length" class="nw-pop">
                  <summary class="nw-link quiet">{{ t('network.inheritedCount', { n: r.inheritedGroups.length }) }}</summary>
                  <div class="nw-pop-body">
                    <p>{{ l('inheritedHint') }}</p>
                    <span v-for="g in r.inheritedGroups" :key="g" class="nw-tag">{{ g }}</span>
                  </div>
                </details>
              </div>
              <span v-else class="nw-meta">{{ l('unknownGroups') }}</span>
            </template>
            <span v-else class="nw-meta">{{ l(r.rule === 'open' ? 'openHint' : 'defaultHint') }}</span>
          </div>
          <button v-if="isEdited(r)" type="button" class="nw-link quiet nw-access-reset" @click="resetRow(r)">{{ l('undo') }}</button>
        </li>
      </ul>
      <p v-if="!rows.length" class="nw-empty">{{ l('noMatches') }}</p>
    </section>
    <p v-else class="nw-empty">{{ l('noRules') }}</p>

    <div v-if="edit && edited.length" class="nw-actionbar">
      <strong>{{ t('network.changeCount', edited.length) }}</strong>
      <span class="nw-spacer" />
      <button type="button" class="nw-link quiet" @click="resetAll">{{ l('resetAll') }}</button>
      <Btn color="primary" @click="review">{{ l('reviewChanges') }}</Btn>
    </div>
  </template>
</template>
<style scoped lang="scss">
.nw-access-proxies {
  margin-bottom: 16px;
  padding: 4px 0;
}
.nw-access-proxy {
  padding: 8px 16px;
}
.nw-access-proxy + .nw-access-proxy {
  border-top: 1px solid var(--border);
}
.nw-access-proxy-line {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex-wrap: wrap;
}
.nw-access-proxy-line strong {
  color: var(--fg);
  max-width: 280px;
}
.nw-access-error {
  color: var(--error);
}
.nw-access-source {
  margin-left: auto;
  max-width: 360px;
}
.nw-access-details {
  margin: 2px 0 0 18px;
}
.nw-access-details > summary {
  padding: 2px 0 !important;
  font-size: var(--text-xs);
}
.nw-access-details p {
  margin: 4px 0;
  font-size: var(--text-sm);
  color: var(--fg-muted);
  overflow-wrap: anywhere;
}
.nw-access-raw {
  font-size: var(--text-xs) !important;
}
.nw-access-note {
  padding: 4px 16px 8px;
  margin: 0;
}
.nw-access-search {
  max-width: 240px;
}
.nw-access-rows {
  list-style: none;
  margin: 0;
  padding: 0;
}
.nw-access-rows > li {
  display: grid;
  grid-template-columns: minmax(140px, 220px) 170px minmax(0, 1fr) 56px;
  align-items: center;
  gap: 12px;
  padding: 8px 16px;
  min-height: 52px;
  border-top: 1px solid var(--border);
}
.nw-access-rows > li.edited {
  background: color-mix(in srgb, var(--accent) 5%, transparent);
}
.nw-access-name {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.nw-access-name strong {
  color: var(--fg);
  font-weight: var(--weight-medium);
}
.nw-access-detail {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  flex-wrap: wrap;
}
.nw-access-perm {
  width: 240px;
  max-width: 100%;
  height: var(--control-height-sm);
  font-size: var(--text-sm);
}
.nw-access-groups {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.nw-tag-x {
  margin-left: 4px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--fg-subtle);
  cursor: pointer;
  font: inherit;
  line-height: 1;
}
.nw-tag-x:hover {
  color: var(--fg);
}
.nw-access-add {
  width: auto;
}
.nw-access-reset {
  justify-self: end;
}
.nw-pop .nw-pop-body .nw-tag {
  margin: 0 4px 4px 0;
}
.nw-actionbar {
  margin-top: 16px;
}
@media (max-width: 760px) {
  .nw-access-rows > li {
    grid-template-columns: minmax(0, 1fr) auto;
  }
  .nw-access-detail {
    grid-column: 1 / -1;
  }
  .nw-access-reset {
    grid-column: 2;
    grid-row: 1;
    display: none;
  }
  .nw-access-search {
    max-width: 140px;
  }
  .nw-access-source {
    margin-left: 18px;
    flex-basis: 100%;
  }
}
</style>
