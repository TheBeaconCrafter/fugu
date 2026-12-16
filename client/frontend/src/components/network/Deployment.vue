<script setup>
import { computed, ref, inject, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { valid, split, spinRequest } from '@/utils/network'
import Btn from '@/components/ui/Btn.vue'
import SelectorPicker from './SelectorPicker.vue'
const { page } = defineProps({ page: { type: String, required: true } })
const { rows, overview, l, edit, net, run, plan, preview } = inject('network')
const spin = page === 'spinup',
  plugin = page === 'plugins'
const ids = ref(split(useRoute().query.servers || '')),
  picker = ref(0)
const types = computed(() => Object.groupBy(rows.value, (r) => r.software))
const form = ref({
  name: '',
  software: 'paper',
  version: '',
  build: '',
  proxies: [],
  groups: [],
  access: { mode: 'default', groups: [] }
})
const temporary = ref(false),
  blueprints = ref([]),
  versions = ref([]),
  builds = ref([]),
  plugins = ref([]),
  source = ref('modrinth'),
  query = ref(''),
  results = ref([]),
  pluginId = ref(''),
  project = ref(''),
  policy = ref('none'),
  artifact = ref(''),
  progress = ref(),
  operation = ref('plugin-upgrade')
function select(id, servers) {
  pluginId.value = id
  ids.value = servers
  picker.value++
}
function drift(p) {
  return new Set(Object.values(p.servers).map((v) => v.version)).size > 1
}
onMounted(() => {
  if (spin)
    run(async () => {
      blueprints.value = await net.getBlueprints()
    })
  if (plugin)
    run(async () => {
      plugins.value = (await net.getPlugins()).plugins
    })
})
watch(
  () => form.value.software,
  (type) => {
    if (plugin || !edit) return
    form.value.version = ''
    versions.value = []
    run(async () => {
      const v = await net.getSoftwareVersions(type)
      if (type === form.value.software) versions.value = v.versions || v
    })
  },
  { immediate: true }
)
watch(
  () => form.value.version,
  async (v) => {
    builds.value = []
    form.value.build = ''
    if (plugin || !v) return
    run(async () => {
      const b = await net.getSoftwareBuilds(form.value.software, v)
      if (v === form.value.version) builds.value = b.builds || b
    })
  }
)
function search() {
  run(async () => {
    const r = await net.searchPlugins({ source: source.value, q: query.value })
    results.value = r.results || r
  })
}
function choose(r) {
  project.value = r.id
  versions.value = []
  form.value.version = ''
  artifact.value = ''
  run(async () => {
    const v = await net.getPluginVersions(source.value, r.id)
    if (project.value !== r.id) return
    versions.value = v.versions || v
  })
}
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
function submit() {
  const f = { ...form.value }
  if (spin) return plan('spinup', spinRequest(f, temporary.value))
  const request = { selector: { servers: ids.value }, restart: policy.value }
  if (!plugin) {
    request.target = artifact.value
      ? { artifact: artifact.value }
      : { type: f.software, version: f.version, build: f.build }
    return plan('software-upgrade', request)
  }
  if (operation.value !== 'plugin-install') request.plugin = pluginId.value
  if (operation.value !== 'plugin-remove') {
    request.source = artifact.value
      ? { type: 'artifact', artifact: artifact.value }
      : { type: source.value, id: project.value, version: f.version }
  }
  plan(operation.value, request)
}
</script>
<template>
  <template v-if="spin">
    <div class="box bar">
      <label
        >{{ l('blueprints')
        }}<select v-model="form.blueprintId">
          <option :value="undefined">{{ l('custom') }}</option>
          <option v-for="b in blueprints" :key="b.id" :value="b.id">{{ b.name }}</option>
        </select></label
      >
      <label
        >{{ l('name') }}<input v-model="form.name" placeholder="survival-2" pattern="[a-z0-9_-]+" required
      /></label>
      <label
        >{{ l('node')
        }}<select v-model="form.nodeId">
          <option :value="undefined">{{ l('auto') }}</option>
          <option v-for="[id, node] in new Map(rows.map((r) => [r.nodeId, r.nodeName]))" :key="id" :value="id">
            {{ node }}
          </option>
        </select></label
      >
      <label
        >{{ l('port') }}<input v-model.number="form.port" type="number" min="1" max="65535" :placeholder="l('auto')"
      /></label>
    </div>
  </template>
  <div v-else-if="plugin" class="box scroll">
    <table>
      <thead>
        <tr>
          <th>{{ l('plugins') }}</th>
          <th v-for="r in rows" :key="r.serverId">{{ r.name }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="p in plugins" :key="p.id">
          <th>
            <button class="link" :disabled="!edit" @click="select(p.id, Object.keys(p.servers))">{{ p.name }}</button>
            <small v-if="drift(p)" class="chip">{{ l('drift') }}</small>
          </th>
          <td v-for="r in rows" :key="r.serverId">
            <button
              v-if="p.servers[r.serverId]"
              class="link"
              :disabled="!edit"
              :aria-pressed="pluginId === p.id && ids.includes(r.serverId)"
              @click="
                () => {
                  select(
                    p.id,
                    pluginId !== p.id
                      ? [r.serverId]
                      : ids.includes(r.serverId)
                        ? ids.filter((i) => i !== r.serverId)
                        : [...ids, r.serverId]
                  )
                }
              "
            >
              {{ p.servers[r.serverId].version }}</button><span v-else>—</span>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-if="!plugins.length">{{ l('empty') }}</p>
  </div>
  <div v-else class="grid proxies">
    <article v-for="(members, type) in types" :key="type" class="box">
      <button
        class="link"
        :disabled="!edit"
        @click="
          () => {
            form.software = type
            select(
              '',
              members.map((m) => m.serverId)
            )
          }
        "
      >
        {{ type }} · {{ members.length }}
      </button>
      <small v-if="new Set(members.map((m) => m.version)).size > 1" class="chip">{{ l('drift') }}</small>
      <details v-for="(group, v) in Object.groupBy(members, (m) => m.version)" :key="v">
        <summary>{{ v }} · {{ group.length }}</summary>
        {{ group.map((r) => r.name).join(', ') }}
      </details>
    </article>
  </div>
  <template v-if="edit">
    <SelectorPicker v-if="!spin" :key="picker" v-model="ids" />
    <div v-if="plugin" class="bar box">
      <label
        >{{ l('action')
        }}<select v-model="operation">
          <option v-for="a in ['plugin-upgrade', 'plugin-install', 'plugin-remove']" :key="a" :value="a">
            {{ l(a) }}
          </option>
        </select></label
      >
      <label>{{ l('pluginId') }}<input v-model="pluginId" /></label>
      <template v-if="operation !== 'plugin-remove'">
        <label
          >{{ l('catalog')
          }}<select
            v-model="source"
            @change="
              () => {
                results = []
                project = ''
                versions = []
                form.version = ''
              }
            "
          >
            <option>modrinth</option>
            <option>hangar</option>
          </select></label
        >
        <input v-model="query" type="search" :aria-label="l('search')" @keyup.enter="search" /><Btn @click="search">{{
          l('search')
        }}</Btn>
        <button v-for="r in results" :key="r.id" class="link" :aria-pressed="r.id === project" @click="choose(r)">
          {{ r.name || r.title }}
        </button>
      </template>
    </div>
    <div v-if="!form.blueprintId && operation !== 'plugin-remove'" class="box bar">
      <label v-if="!plugin"
        >{{ l('software') }}<input v-model.lazy="form.software" list="types" /><datalist id="types">
          <option
            v-for="v in new Set([
              ...Object.keys(types),
              'paper',
              'purpur',
              'fabric',
              'velocity',
              'vanilla',
              'nanolimbo'
            ])"
            :key="v"
          >
            {{ v }}
          </option>
        </datalist></label
      >
      <label
        >{{ l('version')
        }}<select v-model="form.version" :disabled="!!artifact">
          <option value="">—</option>
          <option v-for="v in versions" :key="v.id || v.version || v" :value="v.id || v.version || v">
            {{ v.version || v.name || v }}
          </option>
        </select></label
      >
      <label v-if="!plugin"
        >{{ l('build')
        }}<select v-model="form.build" :disabled="!!artifact">
          <option value="">{{ l('auto') }}</option>
          <option v-for="v in builds" :key="v.build || v.id || v">{{ v.build || v.id || v }}</option>
        </select></label
      >
      <label v-if="!spin"
        >{{ l('upload') }}<input type="file" accept=".jar" @change="upload($event.target.files[0])"
      /></label>
      <progress v-if="progress != null" :value="progress" max="100" /><button
        v-if="artifact"
        class="link"
        @click="artifact = ''"
      >
        {{ l('clear') }} · {{ artifact.slice(0, 10) }}
      </button>
    </div>
    <template v-if="spin">
      <div class="box bar">
        <strong>{{ l('proxies') }}</strong><label v-for="p in overview.proxies" :key="p.serverId"
          ><input v-model="form.proxies" type="checkbox" :value="p.serverId" />{{ p.name }}</label
        >
        <label
          >{{ l('access')
          }}<select v-model="form.access.mode">
            <option value="default">{{ l('default') }}</option>
            <option value="open">{{ l('open') }}</option>
            <option value="permission">{{ l('permission') }}</option>
          </select></label
        >
        <label>{{ l('luck') }}<input @change="form.access.groups = split($event.target.value)" /></label>
        <label>{{ l('groups') }}<input @change="form.groups = split($event.target.value)" /></label>
      </div>
      <div class="box bar">
        <label><input v-model="temporary" type="checkbox" />{{ l('temporary') }}</label>
        <template v-if="temporary"
          ><label v-for="k in ['durationMinutes', 'teardownWhenEmptyMinutes']" :key="k"
            >{{ l(k) }}<input v-model.number="form[k]" type="number" min="1" /></label
        ></template>
      </div>
      <p v-if="form.name">{{ l('join') }} · {{ form.name }}</p></template
    >
    <div class="bar">
      <label v-if="!spin"
        >{{ l('policy')
        }}<select v-model="policy">
          <option v-for="v in ['none', 'restart', 'when-empty']" :key="v" :value="v">{{ l(v) }}</option>
        </select></label
      >
      <Btn
        color="primary"
        :disabled="
          spin
            ? !valid(form.name, form.port) ||
              (!form.blueprintId && !form.version) ||
              (temporary && !(form.durationMinutes > 0))
            : !ids.length ||
              (plugin && operation !== 'plugin-install' && !pluginId) ||
              (operation !== 'plugin-remove' && !artifact && !form.version)
        "
        @click="submit"
        >{{ l('review') }}</Btn
      >
    </div>
  </template>
</template>
