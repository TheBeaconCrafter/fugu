<script setup>
import Multiselect from '@vueform/multiselect'
import SoftwareIcon from './SoftwareIcon.vue'
import Btn from '@/components/ui/Btn.vue'
import { ref, computed, inject, watch } from 'vue'
import { resolve } from '@/utils/network'
const ids = defineModel({ type: Array, required: true })
const { rows, l, overview } = inject('network')
const servers = ref([...ids.value]),
  groups = ref([]),
  match = ref({ software: [], role: [], node: [], name: '' })
const resolved = computed(() =>
  resolve(rows.value, { servers: servers.value, groups: groups.value, match: match.value })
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
  <details class="box">
    <summary>{{ l('targets') }} · {{ resolved.length }} / {{ rows.length }}</summary>
    <div class="bar">
      <Btn type="button" @click="servers = rows.map((r) => r.serverId)">{{ l('all') }}</Btn>
      <button
        class="link"
        type="button"
        @click="
          () => {
            servers = []
            groups = []
          }
        "
      >
        {{ l('clear') }}
      </button>
      <label v-for="g in overview.groups" :key="g.name"
        ><input v-model="groups" type="checkbox" :value="g.name" />{{ g.name }}</label
      >
    </div>
    <div class="bar">
      <label>{{ l('pattern') }}<input v-model="match.name" placeholder="lobby*" /></label>
      <label v-for="k in ['software', 'role', 'node']" :key="k"
        >{{ l(k)
        }}<Multiselect
          v-model="match[k]"
          mode="tags"
          :options="new Set(rows.map((r) => r[k === 'node' ? 'nodeName' : k]))"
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
</template>
