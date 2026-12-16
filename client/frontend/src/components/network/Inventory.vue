<script setup>
import Dropdown from '@/components/ui/Dropdown.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { computed, inject, ref, onMounted, onUnmounted } from 'vue'
import { useRoute } from 'vue-router'
import Btn from '@/components/ui/Btn.vue'
import { warningGroups, warningTitle } from '@/utils/networkWarnings'
import { inventoryGroups, filterRows, split, accessRequest } from '@/utils/network'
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
const grouping = ref(''),
  collapsed = ref(new Set()),
  now = ref(Date.now())
const timer = setInterval(() => (now.value = Date.now()), 30000)
onUnmounted(() => clearInterval(timer))
const members = computed(() => new Map(rows.value.map((r) => [r.serverId, r])))
const mixed = computed(
  () =>
    new Set(
      Object.entries(Object.groupBy(rows.value, (r) => r.software))
        .filter(([, list]) => new Set(list.map((r) => r.version).filter(Boolean)).size > 1)
        .map(([type]) => type)
    )
)
const actions = [
  'start',
  'stop',
  'restart',
  'software-upgrade',
  'plugin-upgrade',
  'config-apply',
  'backup',
  'addGroup'
]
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
  return Math.max(0, Math.ceil((Date.parse(r.temporaryUntil) - now.value) / 60000))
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
    <div class="bar totals">
      <span>{{ rows.length }} {{ l('servers') }}</span>
      <span>{{ rows.filter((r) => r.running).length }} {{ l('running') }}</span>
      <span v-if="overview.groups?.length">{{ overview.groups.length }} {{ l('groups') }}</span>
      <router-link class="link" to="/network/servers">{{ l('viewServers') }}</router-link>
    </div>
    <h2>{{ l('proxies') }} ({{ overview.proxies?.length || 0 }})</h2>
    <p v-if="!overview.proxies?.length">{{ l('noProxies') }}</p>
    <div class="grid proxies proxy-list">
      <article v-for="p in overview.proxies" :key="p.serverId" class="box">
        <div class="bar">
          <h3>
            <SoftwareIcon :software="p.software" :version="p.version" :size="28" />
            <i :class="{ up: p.running }" />{{ p.name }}
          </h3>
          <span
            >{{ p.players ?? '—'
            }}<template v-if="members.get(p.serverId)?.maxPlayers">
              / {{ members.get(p.serverId).maxPlayers }}</template
            >
            {{ l('players') }}</span
          >
        </div>
        <p>{{ p.software }} {{ p.version }} · {{ p.publicHostname || p.proxyId }}</p>
        <details v-if="p.servers?.length">
          <summary>
            {{ $t('network.serverCount', p.servers.length) }} ·
            {{ p.servers.filter((e) => members.get(e.serverId)?.running).length }}
            {{ l('running') }}
          </summary>
          <div class="chips">
            <component
              :is="members.has(e.serverId) ? 'button' : 'span'"
              v-for="e in p.servers"
              :key="e.name"
              class="chip"
              :title="e.name + ' · ' + e.address"
              @click="member = members.get(e.serverId)"
              ><i :class="{ up: members.get(e.serverId)?.running }" /><SoftwareIcon
                :size="15"
                :software="members.get(e.serverId)?.software"
                :version="members.get(e.serverId)?.version"
              /><span class="truncate">{{ e.name }}</span></component
            >
          </div>
        </details>
        <span v-else>{{ $t('network.serverCount', 0) }}</span>
        <small v-if="p.beaconlabs">BeaconLabs {{ p.beaconlabs.version }} · {{ p.proxyId }}</small>
        <p v-if="p.error">{{ p.error }}</p>
      </article>
    </div>
    <h2>{{ l('warnings') }}</h2>
    <div class="box">
      <p v-if="!overview.warnings?.length">{{ l('clearWarnings') }}</p>
      <section v-for="issueGroup in warningGroups(overview.warnings)" :key="issueGroup.key" class="issues">
        <h3>{{ l('issues.' + issueGroup.key) }}</h3>
        <details v-for="(w, i) in issueGroup.items" :key="w.message + i">
          <summary>
            <span class="issue-text" :title="w.message">{{ warningTitle(w) }}</span>
            <span>{{ $t('network.serverCount', w.servers?.length || 0) }}</span>
          </summary>
          <p>{{ w.message }}</p>
          <div class="chips">
            <component
              :is="members.has(id) ? 'button' : 'span'"
              v-for="id in w.servers"
              :key="id"
              class="chip"
              @click="member = members.get(id)"
              >{{ name(id) }}</component
            >
          </div>
        </details>
      </section>
    </div>
  </template>
  <div v-else-if="page === 'access'" class="box scroll">
    <table class="rules">
      <thead>
        <tr>
          <th v-for="k in ['proxyName', 'rule', 'permission', 'luck', 'proxies']" :key="k">
            {{ l(k) }}
          </th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr v-for="r in rules" :key="r.name">
          <td>{{ r.name }}</td>
          <td>
            <Dropdown
              v-model="r.rule"
              :disabled="!edit"
              :aria-label="l('rule')"
              :options="
                ['default', 'open', 'permission'].map((v) => ({
                  value: v,
                  label: l(v)
                }))
              "
            />
          </td>
          <td>
            <input v-model="r.permission" :disabled="!edit" :aria-label="l('permission')" />
          </td>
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
    <p v-if="!rules.length">{{ l('noRules') }}</p>
  </div>
  <template v-else>
    <div class="bar filters">
      <input v-model="filters.search" type="search" :placeholder="l('search')" :aria-label="l('search')" />
      <Dropdown
        v-for="k in ['groups', 'software', 'nodeName', 'role', 'running']"
        :key="k"
        v-model="filters[k]"
        :label="l(k)"
        :options="[
          { value: '', label: l('all') },
          ...[...new Set(rows.flatMap((r) => r[k] ?? []))].map((v) => ({
            value: String(v),
            label:
              (k === 'running' ? l(v ? 'online' : 'offline') : v) +
              ' (' +
              filterRows(rows, { [k]: String(v) }).length +
              ')'
          }))
        ]"
      />
      <Dropdown
        v-model="grouping"
        :label="l('groupBy')"
        :options="
          ['', 'onProxies', 'groups'].map((value) => ({
            value,
            label: l(value === 'onProxies' ? 'proxies' : value || 'all')
          }))
        "
        @change="collapsed.clear()"
      />
      <span>{{ filtered.length }} / {{ rows.length }}</span>
    </div>
    <div v-if="edit && selected.length" class="bar box bulk">
      <button class="link" @click="selected = []">{{ l('clear') }}</button>
      {{ selected.length }}
      {{ l('selected') }}
      <Dropdown
        v-model="action"
        :aria-label="l('action')"
        :options="actions.map((a) => ({ value: a, label: l(a) }))"
      />
      <Dropdown
        v-if="action === 'addGroup'"
        v-model="group"
        :aria-label="l('groups')"
        :options="overview.groups.map((g) => ({ value: g.name, label: g.name }))"
      />
      <router-link
        v-if="['software-upgrade', 'plugin-upgrade', 'config-apply'].includes(action)"
        :to="{
          path: '/network/' + action.split('-')[0].replace(/^plugin$/, 'plugins'),
          query: { servers: selected.join(',') }
        }"
        >{{ l('continue') }}</router-link
      >
      <Btn v-else color="primary" :disabled="action === 'addGroup' && !group" @click="bulk">{{
        l('review')
      }}</Btn>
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
              v-for="k in [
                'name',
                'proxyName',
                'software',
                'version',
                'players',
                'nodeName',
                'port',
                'groups'
              ]"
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
        <tbody v-for="[key, list] in inventoryGroups(filtered, grouping)" :key="key">
          <tr v-if="grouping">
            <th colspan="9">
              <button
                class="link"
                :aria-expanded="!collapsed.has(key)"
                @click="collapsed.has(key) ? collapsed.delete(key) : collapsed.add(key)"
              >
                {{ collapsed.has(key) ? '▸' : '▾' }}
                {{ key ? (grouping === 'groups' ? key : name(key)) : l('unassigned') }}
                · {{ list.length }}
              </button>
            </th>
          </tr>
          <tr v-for="r in collapsed.has(key) ? [] : list" :key="r.serverId" @click="member = r">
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
            <td>
              {{ r.proxyName }}
              <span v-for="id in r.onProxies" :key="id" class="chip">{{ name(id) }}</span>
            </td>
            <td>
              <SoftwareIcon :software="r.software" :version="r.version" />
              {{ r.software }}
            </td>
            <td>
              <span
                :class="{ mixed: mixed.has(r.software) }"
                :title="mixed.has(r.software) ? l('drift') : undefined"
                >{{ r.version || '—' }}</span
              >
            </td>
            <td class="num">
              <span class="mobile">{{ l('players') }}&nbsp;</span>{{ r.players ?? '—'
              }}<template v-if="r.maxPlayers"> / {{ r.maxPlayers }}</template>
            </td>
            <td>{{ r.nodeName }}</td>
            <td class="num">{{ r.port }}</td>
            <td>
              <span v-for="g in r.groups" :key="g" class="chip">{{ g }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <p v-if="!filtered.length">{{ l('noMatches') }}</p>
    </div>
  </template>
  <MemberDrawer v-if="member" :member="member" @close="member = null" />
</template>
