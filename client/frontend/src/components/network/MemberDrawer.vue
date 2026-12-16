<script setup>
import SoftwareIcon from './SoftwareIcon.vue'
import { inject, onMounted, ref } from 'vue'
import { split, diff } from '@/utils/network'
import Ace from '@/components/ui/Ace.vue'
import Btn from '@/components/ui/Btn.vue'
const props = defineProps({ member: { type: Object, required: true } })
const emit = defineEmits(['close'])
const { net, exclude, run, l, edit, preview } = inject('network')
const { serverId: id, role, proxyName, groups, notes } = props.member
const form = ref({ role, proxyName, groups, notes }),
  dialog = ref(),
  detail = ref({}),
  files = ref([]),
  file = ref(),
  raw = ref(''),
  patches = ref({}),
  mode = ref('raw')
onMounted(() => {
  dialog.value.showModal()
  run(async () => {
    detail.value = await net.getMember(id)
  })
  run(async () => {
    files.value = await net.getKeyFiles(id)
  })
})
function load(path) {
  run(async () => {
    file.value = await net.getKeyFile(id, path)
    raw.value = file.value.raw
    patches.value = {}
    mode.value = 'raw'
  })
}
function save() {
  const path = file.value.path,
    data =
      mode.value === 'raw'
        ? { raw: raw.value }
        : { patches: Object.entries(patches.value).map(([path, value]) => ({ op: 'set', path, value })) }
  preview(path, data.raw !== undefined ? diff({ before: file.value.raw, after: data.raw }) : data, async () => {
    await net.saveKeyFile(id, path, data)
    load(path)
  })
}
function update() {
  const data = { ...form.value }
  preview(props.member.name, data, async () => {
    await net.updateMember(id, data)
    emit('close')
  })
}
</script>
<template>
  <dialog ref="dialog" class="box drawer" @cancel="$emit('close')">
    <div class="bar">
      <h2><SoftwareIcon :software="member.software" :version="member.version" /> {{ member.name }}</h2>
      <Btn @click="$emit('close')">{{ l('close') }}</Btn>
    </div>
    <p>{{ member.software }} {{ member.version }} · {{ member.confidence }} · {{ member.jar }}</p>
    <p>{{ l('access') }} · {{ member.access || '—' }}</p>
    <p>{{ l('proxies') }} · {{ member.onProxies?.join(', ') }}</p>
    <details>
      <summary>{{ l('plugins') }} · {{ member.pluginCount }}</summary>
      <p v-for="p in detail.detection?.plugins || detail.plugins" :key="p.id">{{ p.name }} {{ p.version }}</p>
    </details>
    <fieldset :disabled="!edit">
      <label v-for="k in ['role', 'proxyName', 'notes']" :key="k">{{ l(k) }}<input v-model="form[k]" /></label>
      <label
        >{{ l('groups')
        }}<input :value="form.groups?.join(', ')" @change="form.groups = split($event.target.value)"
      /></label>
      <Btn v-if="edit" @click="update">{{ l('review') }}</Btn>
    </fieldset>
    <h3>{{ l('files') }}</h3>
    <div class="bar">
      <button v-for="f in files" :key="f.path" class="link" @click="load(f.path)">{{ f.path }}</button>
    </div>
    <template v-if="file"
      ><h3>{{ file.path }}</h3>
      <div v-if="file.editor?.fields?.length" class="bar">
        <Btn v-for="m in ['raw', 'fields']" :key="m" @click="mode = m">{{ l(m) }}</Btn>
      </div>
      <Ace
        v-if="mode === 'raw'"
        id="network-key-file"
        v-model="raw"
        class="editor"
        :file="file.path"
        :read-only="!edit"
      />
      <fieldset v-else :disabled="!edit">
        <label v-for="f in file.editor.fields" :key="f.path"
          >{{ f.label || f.path
          }}<input :value="patches[f.path] ?? f.value" @input="patches[f.path] = $event.target.value"
        /></label>
      </fieldset>
      <Btn v-if="edit" @click="save">{{ l('review') }}</Btn></template
    >
    <div v-if="edit" class="drawer-foot">
      <button class="link quiet" @click="exclude(member, () => emit('close'))">{{ l('excludeAction') }}</button>
      <small>{{ l('excludeShort') }}</small>
    </div>
  </dialog>
</template>
