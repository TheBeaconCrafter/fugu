<script setup>
import Toggle from '@/components/ui/Toggle.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { computed, ref, inject, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import { pluginRow, valid, split, spinRequest } from '@/utils/network'
import Btn from '@/components/ui/Btn.vue'
import SelectorPicker from './SelectorPicker.vue'
const { page } = defineProps({ page: { type: String, required: true } })
const { rows, overview, l, edit, net, run, plan, preview } = inject('network')
const spin = page === 'spinup',
  plugin = page === 'plugins'
const ids = ref(split(useRoute().query.servers || '')),
  picker = ref(0)
const filter = ref({})
const backup = ref(false)
const jarInput = ref()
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

onMounted(() => {
  if (spin)
    run(async () => {
      blueprints.value = await net.getBlueprints()
    })
  if (plugin)
    run(async () => {
      plugins.value = (await net.getPlugins()).plugins.map(pluginRow)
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
    if (filter.value.version?.length) request.selector.match = { software: filter.value.software, version: filter.value.version }
    if (backup.value) request.backup = true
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
    <div class="box bar fields">
      <label
        >{{ l('blueprints')
        }}<Dropdown
          v-model="form.blueprintId"
          :options="[
            { value: '', label: l('custom') },
            ...blueprints.map((b) => ({ value: b.id, label: b.name }))
          ]"
      /></label>
      <label
        >{{ l('name') }}<input v-model="form.name" placeholder="survival-2" pattern="[a-z0-9_-]+" required
      /></label>
      <label
        >{{ l('node')
        }}<Dropdown
          v-model="form.nodeId"
          :options="[
            { value: '', label: l('auto') },
            ...[...new Map(rows.map((r) => [r.nodeId, r.nodeName]))].map(([id, node]) => ({
              value: id,
              label: node
            }))
          ]"
      /></label>
      <label
        >{{ l('port')
        }}<input v-model.number="form.port" type="number" min="1" max="65535" :placeholder="l('auto')"
      /></label>
    </div>
  </template>
  <div v-else-if="plugin" class="box scroll matrix">
    <table>
      <thead>
        <tr>
          <th>{{ l('plugins') }}</th>
          <th v-for="r in rows" :key="r.serverId">
            <SoftwareIcon :software="r.software" :version="r.version" /> {{ r.name }}
          </th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="p in plugins" :key="p.id">
          <th>
            <button class="link" :disabled="!edit" @click="select(p.id, Object.keys(p.servers))">
              {{ p.name }}
            </button>
            <small v-if="p.drift" class="chip">{{ l('drift') }}</small>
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
              {{ p.servers[r.serverId].version }}</button
            ><span v-else>—</span>
          </td>
        </tr>
      </tbody>
    </table>
    <p v-if="!plugins.length">{{ l('noPlugins') }}</p>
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
        <SoftwareIcon :software="type" :size="28" /> {{ type }} · {{ members.length }}
      </button>
      <small v-if="new Set(members.map((m) => m.version)).size > 1" class="chip">{{ l('drift') }}</small>
      <details v-for="(group, v) in Object.groupBy(members, (m) => m.version)" :key="v">
        <summary>{{ v }} · {{ group.length }}</summary>
        {{ group.map((r) => r.name).join(', ') }}
      </details>
    </article>
  </div>
  <template v-if="edit">
    <SelectorPicker v-if="!spin" :key="picker" v-model="ids" v-model:filter="filter" :expanded="!plugin" />
    <div v-if="plugin" class="bar box">
      <label
        >{{ l('action')
        }}<Dropdown
          v-model="operation"
          :options="['plugin-upgrade', 'plugin-install', 'plugin-remove'].map((a) => ({ value: a, label: l(a) }))"
      /></label>
      <label>{{ l('pluginId') }}<input v-model="pluginId" /></label>
      <template v-if="operation !== 'plugin-remove'">
        <label
          >{{ l('catalog')
          }}<Dropdown
            v-model="source"
            :options="[
              { value: 'modrinth', label: 'modrinth' },
              { value: 'hangar', label: 'hangar' }
            ]"
            @change="
              () => {
                results = []
                project = ''
                versions = []
                form.version = ''
              }
            "
        /></label>
        <input v-model="query" type="search" :aria-label="l('search')" @keyup.enter="search" /><Btn
          @click="search"
          >{{ l('search') }}</Btn
        >
        <button v-for="r in results" :key="r.id" class="link" :aria-pressed="r.id === project" @click="choose(r)">
          {{ r.name || r.title }}
        </button>
      </template>
    </div>
    <div v-if="!form.blueprintId && operation !== 'plugin-remove'" class="box bar fields">
      <label v-if="!plugin"
        >{{ l('software')
        }}<Dropdown
          v-model="form.software"
          :options="
            [
              'paper',
              'velocity',
              'bungeecord',
              'waterfall',
              'purpur',
              'folia',
              'spigot',
              'vanilla',
              'fabric',
              'forge',
              'neoforge',
              'nanolimbo'
            ].map((value) => ({ value, label: value }))
          "
        >
          <template #singlelabel="{ value }"
            ><span class="multiselect-single-label"
              ><SoftwareIcon :software="value.value" /> {{ value.label }}</span
            ></template
          >
          <template #option="{ option }"
            ><SoftwareIcon :software="option.value" /> {{ option.label }}</template
          ></Dropdown
        ></label
      >
      <label
        >{{ l('version')
        }}<Dropdown
          v-model="form.version"
          :disabled="!!artifact"
          :options="[
            { value: '', label: '—' },
            ...versions.map((v) => ({ value: v.id || v.version || v, label: v.version || v.name || v }))
          ]"
      /></label>
      <label v-if="!plugin"
        >{{ l('build')
        }}<Dropdown
          v-model="form.build"
          :disabled="!!artifact"
          :options="[
            { value: '', label: l('auto') },
            ...builds.map((v) => ({ value: v.build || v.id || v, label: v.build || v.id || v }))
          ]"
      /></label>
      <details v-if="!spin" class="jar-upload">
        <summary>{{ l('upload') }} {{ artifact ? '· ' + artifact.slice(0, 8) : '' }}</summary>
        <div class="file-pick">
          <input ref="jarInput" type="file" accept=".jar" @change="upload($event.target.files[0]); $event.target.value = ''" />
          <div class="jar-row">
            <Btn type="button" :disabled="progress != null" @click="jarInput.click()">{{ l('chooseJar') }}</Btn>
            <progress v-if="progress != null" :value="progress" max="100" />
            <small v-else-if="artifact" :title="artifact">{{ artifact.slice(0, 12) }}</small>
            <button v-if="artifact" type="button" class="link" @click="artifact = ''">{{ l('clear') }}</button>
          </div>
        </div>
      </details>
    </div>
    <template v-if="spin">
      <div class="box bar fields">
        <strong>{{ l('proxies') }}</strong
        ><label v-for="p in overview.proxies" :key="p.serverId"
          ><input v-model="form.proxies" type="checkbox" :value="p.serverId" /><SoftwareIcon :software="p.software" :version="p.version" :size="16"/>{{ p.name }}</label
        >
        <label
          >{{ l('access')
          }}<Dropdown
            v-model="form.access.mode"
            :options="[
              { value: 'default', label: l('default') },
              { value: 'open', label: l('open') },
              { value: 'permission', label: l('permission') }
            ]"
        /></label>
        <label>{{ l('luck') }}<input @change="form.access.groups = split($event.target.value)" /></label>
        <label>{{ l('groups') }}<input @change="form.groups = split($event.target.value)" /></label>
      </div>
      <div class="box bar fields">
        <Toggle v-model="temporary" :label="l('temporary')" />
        <template v-if="temporary"
          ><label v-for="k in ['durationMinutes', 'teardownWhenEmptyMinutes']" :key="k"
            >{{ l(k) }}<input v-model.number="form[k]" type="number" min="1" /></label
        ></template>
      </div>
      <p v-if="form.name">{{ l('join') }} · {{ form.name }}</p></template
    >
    <Toggle v-if="!spin && !plugin" v-model="backup" :label="l('backupFirst')" :hint="l('backupHint')" />
    <div class="submit-row">
      <label v-if="!spin"
        >{{ l('policy')
        }}<Dropdown
          v-model="policy"
          :options="['none', 'restart', 'when-empty'].map((v) => ({ value: v, label: l(v) }))"
      /></label>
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
