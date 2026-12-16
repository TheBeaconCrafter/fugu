<script setup>
import Multiselect from '@vueform/multiselect'
import SoftwareIcon from './SoftwareIcon.vue'
import Btn from '@/components/ui/Btn.vue'
import { ref, computed, inject, watch } from 'vue'
import { resolve, versionLines, matchVersion } from '@/utils/network'
const props = defineProps({ expanded: Boolean })
const filter = defineModel('filter', { type: Object, default: () => ({}) })
const ids = defineModel({ type: Array, required: true })
const { rows, l, overview } = inject('network')
const servers = ref([...ids.value]),
  groups = ref([]),
  match = ref({ software: [], role: [], node: [], name: '' })
const lines = computed(() => versionLines(rows.value))
const line = ref('')
const later = ref(false)
const expression = computed({
  get: () => line.value + (line.value && later.value ? '+' : ''),
  set: (value) => {
    later.value = value.length > 1 && value.endsWith('+')
    line.value = later.value ? value.slice(0, -1) : value
  }
})
const version = computed(() => (expression.value ? [expression.value] : []))
function selected(type, value) {
  return match.value.software.length === 1 && match.value.software[0] === type && line.value === value
}
function choose(type, value) {
  if (selected(type, value)) {
    line.value = ''
    match.value.software = []
  } else {
    match.value.software = [type]
    line.value = value
  }
}
function clear() {
  servers.value = []
  groups.value = []
  line.value = ''
  later.value = false
  match.value = { software: [], role: [], node: [], name: '' }
}
const criteria = computed(() => ({ ...match.value, version: version.value }))
watch(
  criteria,
  (value) => {
    filter.value = value
  },
  { immediate: true }
)
const resolved = computed(() =>
  resolve(rows.value, { servers: servers.value, groups: groups.value, match: criteria.value })
)
watch(
  resolved,
  (v) => {
    ids.value = v
  },
  { immediate: true }
)
</script>
<template>
  <details class="box" :open="props.expanded">
    <summary>{{ l('targets') }} · {{ resolved.length }} / {{ rows.length }}</summary>
    <div class="bar">
      <strong>{{ l('currentVersion') }}</strong>
      <label><input v-model="later" type="checkbox" />{{ l('andLater') }}</label>
      <button class="link" type="button" @click="clear">{{ l('clear') }}</button>
    </div>
    <div v-for="item in lines" :key="item.software" class="version-lines">
      <span><SoftwareIcon :software="item.software" :size="16" /> {{ item.software }}</span>
      <div class="version-chips">
      <button
        v-for="[value, count] in item.lines"
        :key="value"
        type="button"
        class="chip"
        :aria-pressed="selected(item.software, value)"
        @click="choose(item.software, value)"
      >
        {{ value }}{{ later ? '+' : '' }} ({{
          later
            ? rows.filter((r) => r.software === item.software && matchVersion(value + '+', r.version)).length
            : count
        }})
      </button>
      </div>
    </div>
    <p aria-live="polite" class="target-names">
      {{ l('targets') }} ({{ resolved.length }}) ·
      {{
        rows
          .filter((r) => resolved.includes(r.serverId))
          .map((r) => r.name)
          .join(', ') || '—'
      }}
    </p>
    <details>
      <summary>{{ l('moreFilters') }}</summary>
      <div class="bar">
        <Btn type="button" @click="servers = rows.map((r) => r.serverId)">{{ l('all') }}</Btn>
        <label v-for="g in overview.groups" :key="g.name"
          ><input v-model="groups" type="checkbox" :value="g.name" />{{ g.name }}</label
        >
      </div>
      <div class="bar">
        <label>{{ l('versionFilter') }}<input v-model.trim="expression" placeholder=">=1.21, <26" /></label>
        <label>{{ l('pattern') }}<input v-model="match.name" placeholder="lobby*" /></label>
        <label v-for="k in ['software', 'role', 'node']" :key="k"
          >{{ l(k)
          }}<Multiselect
            v-model="match[k]"
            mode="tags"
            :options="[...new Set(rows.map((r) => r[k === 'node' ? 'nodeName' : k]))]"
        /></label>
      </div>
      <div class="grid">
        <label v-for="r in rows" :key="r.serverId"
          ><input v-model="servers" type="checkbox" :value="r.serverId" /><SoftwareIcon
            :software="r.software"
            :size="16"
          />
          {{ r.name }}</label
        >
      </div>
    </details>
  </details>
</template>
