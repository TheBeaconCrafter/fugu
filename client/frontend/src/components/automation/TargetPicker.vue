<script setup>
/* eslint-disable vue/no-mutating-props -- the target selection is the editor's reactive state, edited in place */
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import GameBanner from '@/components/server/GameBanner.vue'
import { resolveTargets, serverTypes } from '@/utils/automations'
import { normalizeQuery } from '@/utils/serverList'

// Targets of an automation: "all servers I can access", or any mix of
// explicit servers, nodes and server types (combined as a union).
const props = defineProps({
  targets: { type: Object, required: true },
  servers: { type: Array, default: () => null },
  nodes: { type: Array, default: () => [] },
  error: { type: String, default: () => '' }
})

const { t } = useI18n()
const tab = ref('servers')
const query = ref('')

const types = computed(() => serverTypes(props.servers || []))
const matched = computed(() => resolveTargets(props.targets, props.servers || []))
const filteredServers = computed(() => {
  const q = normalizeQuery(query.value)
  const list = props.servers || []
  if (!q) return list
  return list.filter(s => [s.name, s.type, s.node ? s.node.name : ''].join(' ').toLowerCase().indexOf(q) !== -1)
})

function toggle(list, value) {
  const arr = props.targets[list]
  const i = arr.indexOf(value)
  if (i === -1) arr.push(value)
  else arr.splice(i, 1)
}

function countFor(key) {
  return props.targets[key].length
}

function typeServers(type) {
  return (props.servers || []).filter(s => s.type === type).length
}

function nodeServers(id) {
  return (props.servers || []).filter(s => s.node && Number(s.node.id) === Number(id)).length
}
</script>

<template>
  <!-- eslint-disable vue/no-mutating-props -->
  <div class="target-picker">
    <label class="switch-wrapper target-all">
      <input v-model="targets.all" type="checkbox" />
      <span class="switch" />
      <div class="label" v-text="t('automations.targets.all')" />
      <div class="hint" v-text="t('automations.targets.allHint')" />
    </label>

    <template v-if="!targets.all">
      <div class="segmented segmented-fill target-tabs" role="tablist">
        <button v-for="k in ['servers', 'nodes', 'types']" :key="k" type="button" role="tab" :aria-selected="tab === k" :class="['segment', tab === k ? 'active' : '']" @click="tab = k">
          {{ t('automations.targets.' + k) }}<span v-if="countFor(k)" class="segment-count" v-text="countFor(k)" />
        </button>
      </div>

      <div v-if="tab === 'servers'" class="target-pane">
        <label v-if="(servers || []).length > 6" class="search-input search-sm">
          <icon name="search" />
          <span class="sr-only" v-text="t('automations.targets.search')" />
          <input v-model="query" type="search" :placeholder="t('automations.targets.search')" />
        </label>
        <p v-if="servers === null" class="inline-note" v-text="t('common.Loading')" />
        <p v-else-if="servers.length === 0" class="inline-note" v-text="t('automations.targets.noServers')" />
        <div v-else class="check-list">
          <label v-for="s in filteredServers" :key="s.id" class="check-row server-check">
            <input type="checkbox" :checked="targets.servers.indexOf(s.id) !== -1" @change="toggle('servers', s.id)" />
            <game-banner :server="s" size="thumb" />
            <span class="check-text">
              <span class="truncate" v-text="s.name" />
              <span class="truncate text-subtle">{{ s.type }}<template v-if="s.node"> · {{ s.node.name }}</template></span>
            </span>
          </label>
        </div>
      </div>

      <div v-else-if="tab === 'nodes'" class="target-pane">
        <p v-if="nodes.length === 0" class="inline-note" v-text="t('automations.targets.noNodes')" />
        <div v-else class="check-list">
          <label v-for="n in nodes" :key="n.id" class="check-row">
            <input type="checkbox" :checked="targets.nodes.map(Number).indexOf(Number(n.id)) !== -1" @change="toggle('nodes', n.id)" />
            <span class="check-text">
              <span class="truncate" v-text="n.name" />
              <span class="truncate text-subtle" v-text="t('automations.targets.serverCount', { n: nodeServers(n.id) }, nodeServers(n.id))" />
            </span>
          </label>
        </div>
      </div>

      <div v-else class="target-pane">
        <p v-if="types.length === 0" class="inline-note" v-text="t('automations.targets.noTypes')" />
        <div v-else class="check-list">
          <label v-for="ty in types" :key="ty" class="check-row">
            <input type="checkbox" :checked="targets.types.indexOf(ty) !== -1" @change="toggle('types', ty)" />
            <span class="check-text">
              <span class="truncate" v-text="ty" />
              <span class="truncate text-subtle" v-text="t('automations.targets.serverCount', { n: typeServers(ty) }, typeServers(ty))" />
            </span>
          </label>
        </div>
      </div>
      <p class="mini-hint" v-text="t('automations.targets.unionHint')" />
    </template>

    <p v-if="error" class="mini-error" v-text="error" />
    <p v-else-if="servers" class="target-match">
      <span class="tabular" v-text="t('automations.targets.matches', { n: matched.length }, matched.length)" />
      <span v-if="matched.length" class="truncate text-subtle" :title="matched.map(s => s.name).join(', ')" v-text="matched.slice(0, 4).map(s => s.name).join(', ') + (matched.length > 4 ? ', …' : '')" />
    </p>
  </div>
</template>
