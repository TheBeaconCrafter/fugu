<script setup>
import { computed, inject, ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { filterRows, split, accessRequest } from '@/utils/network'
import MemberDrawer from './MemberDrawer.vue'
const props = defineProps({ page: { type: String, required: true } })
const { overview, rows, l, net, run, plan, edit, has, name, preview } = inject('network')
const route = useRoute(),
  filters = ref({}),
  sort = ref('name'),
  dir = ref(1),
  selected = ref([]),
  member = ref(),
  rules = ref([]),
  action = ref('start'),
  group = ref('')
const filtered = computed(() => filterRows(rows.value, filters.value, sort.value, dir.value))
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
function toggle() {
  selected.value = filtered.value.every((r) => selected.value.includes(r.serverId))
    ? []
    : filtered.value.map((r) => r.serverId)
}
function remaining(r) {
  return Math.max(0, Math.ceil((Date.parse(r.temporaryUntil) - Date.now()) / 60000))
}
onMounted(() => {
  if (props.page === 'access')
    run(async () => {
      const data = await net.getAccess()
      rules.value = (Array.isArray(data) ? data : data.entries || []).map((r) => ({
        ...r,
        rule: r.rule === 'always-allowed' ? 'open' : r.rule
      }))
    })
  if (props.page === 'servers') member.value = rows.value.find((r) => r.serverId === route.query.server)
})
</script>
<template>
  <template v-if="page === 'overview'">
    <div class="grid">
      <div v-for="k in ['proxies', 'servers', 'running', 'groups']" :key="k" class="box metric">
        <span>{{ l(k) }}</span><strong>{{
          k === 'servers'
            ? rows.length
            : k === 'running'
              ? rows.filter((r) => r.running).length
              : overview[k]?.length || 0
        }}</strong>
      </div>
    </div>
    <h2>{{ l('proxies') }}</h2>
    <div class="grid proxies">
      <article v-for="p in overview.proxies" :key="p.serverId" class="box">
        <h3><i :class="{ up: p.running }" />{{ p.name }}</h3>
        <p>{{ p.software }} {{ p.version }} · {{ p.publicHostname || p.proxyId }}</p>
        <div class="bar">
          <span>{{ p.players ?? '—' }} {{ l('players') }}</span
          ><span>{{ p.servers?.length || 0 }} {{ l('servers') }}</span>
        </div>
        <small v-if="p.beaconlabs">BeaconLabs {{ p.beaconlabs.version }} · {{ p.proxyId }}</small>
        <p v-if="p.error">{{ p.error }}</p>
      </article>
    </div>
    <h2>{{ l('warnings') }}</h2>
    <div class="box">
      <p v-if="!overview.warnings?.length">{{ l('clearWarnings') }}</p>
      <div v-for="(w, i) in overview.warnings" :key="i" class="step bar">
        {{ w.message }}
        <router-link v-for="id in w.servers" :key="id" :to="{ path: '/network/servers', query: { server: id } }">{{
          name(id)
        }}</router-link>
      </div>
    </div>
  </template>
  <div v-else-if="page === 'access'" class="box scroll">
    <table class="rules">
      <thead>
        <tr>
          <th v-for="k in ['proxyName', 'rule', 'permission', 'luck', 'proxies']" :key="k">{{ l(k) }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in rules" :key="r.name">
          <td>{{ r.name }}</td>
          <td>
            <select v-model="r.rule" :disabled="!edit" :aria-label="l('rule')">
              <option v-for="v in ['default', 'open', 'permission']" :key="v" :value="v">{{ l(v) }}</option>
            </select>
          </td>
          <td><input v-model="r.permission" :disabled="!edit" :aria-label="l('permission')" /></td>
          <td>
            <input
              :value="r.groups?.join(', ')"
              :disabled="!edit"
              :aria-label="l('luck')"
              @change="r.groups = split($event.target.value)"
            />
          </td>
          <td>{{ r.proxies?.join(', ') }}</td>
          <td>
            <Btn v-if="edit" @click="plan('access-apply', accessRequest(r))">{{ l('review') }}</Btn>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-if="!rules.length">{{ l('empty') }}</p>
  </div>
  <template v-else>
    <div class="bar">
      <input v-model="filters.search" type="search" :placeholder="l('search')" :aria-label="l('search')" />
      <select
        v-for="k in ['groups', 'software', 'nodeName', 'role', 'running']"
        :key="k"
        v-model="filters[k]"
        :aria-label="l(k)"
      >
        <option :value="undefined">{{ l(k) }}</option>
        <option v-for="v in new Set(rows.flatMap((r) => r[k] ?? []))" :key="v" :value="String(v)">
          {{ k === 'running' ? l(v ? 'online' : 'offline') : v }}
        </option>
      </select>
      <span>{{ filtered.length }} / {{ rows.length }}</span>
    </div>
    <div v-if="edit && selected.length" class="bar box">
      {{ selected.length }} {{ l('selected') }}
      <select v-model="action" :aria-label="l('action')">
        <option v-for="a in actions" :key="a" :value="a">{{ l(a) }}</option>
      </select>
      <select v-if="action === 'addGroup'" v-model="group" :aria-label="l('groups')">
        <option v-for="g in overview.groups" :key="g.name">{{ g.name }}</option>
      </select>
      <router-link
        v-if="['software-upgrade', 'plugin-upgrade', 'config-apply'].includes(action)"
        :to="{
          path: '/network/' + action.split('-')[0].replace(/^plugin$/, 'plugins'),
          query: { servers: selected.join(',') }
        }"
        >{{ l('continue') }}</router-link
      >
      <Btn v-else :disabled="action === 'addGroup' && !group" @click="bulk">{{ l('review') }}</Btn>
    </div>
    <div class="box scroll">
      <table class="inventory">
        <thead>
          <tr>
            <th v-if="edit">
              <input
                type="checkbox"
                :aria-label="l('all')"
                :checked="!!filtered.length && filtered.every((r) => selected.includes(r.serverId))"
                @change="toggle"
              />
            </th>
            <th
              v-for="k in ['name', 'proxyName', 'software', 'players', 'nodeName', 'port', 'groups']"
              :key="k"
              :class="{ num: ['players', 'port'].includes(k) }"
            >
              <button
                class="link"
                @click="
                  () => {
                    dir = sort === k ? -dir : 1
                    sort = k
                  }
                "
              >
                {{ l(k) }} {{ sort === k ? (dir === 1 ? '↑' : '↓') : '' }}
              </button>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in filtered" :key="r.serverId" @click="member = r">
            <td v-if="edit" @click.stop>
              <input v-model="selected" type="checkbox" :value="r.serverId" :aria-label="r.name" />
            </td>
            <td>
              <button class="link truncate" :title="r.name">
                <i
                  :class="{ up: r.running }"
                  :title="l(r.running == null ? 'unknown' : r.running ? 'online' : 'offline')"
                />{{ r.name }}
              </button>
              <small v-if="r.temporaryUntil" class="chip">{{ remaining(r) }} {{ l('minutes') }}</small>
            </td>
            <td>{{ r.proxyName }}</td>
            <td><Icon name="server" /> {{ r.software }} {{ r.version }}</td>
            <td class="num">
              <span class="mobile">{{ l('players') }}&nbsp;</span>{{ r.players ?? '—' }}
            </td>
            <td>{{ r.nodeName }}</td>
            <td class="num">{{ r.port }}</td>
            <td>
              <span v-for="g in r.groups" :key="g" class="chip">{{ g }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-if="!filtered.length">{{ l('empty') }}</p>
    </div>
    <MemberDrawer v-if="member" :member="member" @close="member = null" />
  </template>
</template>
