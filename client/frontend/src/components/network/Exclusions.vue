<script setup>
// servers hidden from the network screen: include them again or hide more
// (docs/features/network.md, "Excluded servers")
import { computed, inject, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { loadAllServers } from '../automation/lookups'
import { pickableServers } from '@/utils/networkAutoUpdate'
import Btn from '@/components/ui/Btn.vue'
const { api, net, run, l, edit, busy, excluded, setExcluded } = inject('network')
const route = useRoute(),
  open = ref(false),
  picking = ref(false),
  servers = ref(),
  search = ref(''),
  chosen = ref([])
const options = computed(() => pickableServers(servers.value, excluded.value, search.value))
onMounted(() => {
  open.value = route.hash === '#excluded'
})
function startPicking() {
  picking.value = true
  chosen.value = []
  search.value = ''
  if (!servers.value)
    run(async () => {
      servers.value = await loadAllServers(api)
    })
}
async function excludeChosen() {
  const ids = [...chosen.value]
  await setExcluded(() => net.excludeServers(ids))
  picking.value = false
}
const include = (id) => setExcluded(() => net.includeServer(id))
</script>
<template>
  <details id="excluded" class="box excluded" :open="open" @toggle="open = $event.target.open">
    <summary>{{ l('excludedServers') }} · {{ excluded.length }}</summary>
    <p>{{ l('excludedHint') }}</p>
    <ul v-if="excluded.length" class="excluded-list">
      <li v-for="s in excluded" :key="s.serverId">
        <span class="truncate" :title="s.name">{{ s.name }}</span>
        <small>{{ s.missing ? l('excludedMissing') : [s.nodeName, s.type].filter(Boolean).join(' · ') }}</small>
        <button v-if="edit" class="link" :disabled="busy" @click="include(s.serverId)">{{ l('includeAgain') }}</button>
      </li>
    </ul>
    <p v-else>{{ l('noExcluded') }}</p>
    <template v-if="edit">
      <button v-if="!picking" class="link" @click="startPicking">{{ l('excludeMore') }}</button>
      <div v-else class="picker">
        <input v-model="search" type="search" :placeholder="l('search')" :aria-label="l('search')" />
        <p v-if="!servers">{{ l('loading') }}</p>
        <div v-else class="picker-list">
          <label v-for="s in options" :key="s.id"
            ><input v-model="chosen" type="checkbox" :value="s.id" /><span class="truncate" :title="s.name">{{ s.name }}</span
            ><small>{{ s.node?.name || s.id }}</small></label
          >
          <p v-if="!options.length">{{ l('noMatches') }}</p>
        </div>
        <div class="bar">
          <Btn @click="picking = false">{{ l('cancel') }}</Btn>
          <Btn color="primary" :disabled="!chosen.length || busy" @click="excludeChosen">{{
            $t('network.excludeSelected', chosen.length)
          }}</Btn>
        </div>
      </div>
    </template>
  </details>
</template>
