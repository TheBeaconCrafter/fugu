<script setup>
import { ref, inject, onMounted, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Toggle from '@/components/ui/Toggle.vue'
import Variables from '@/components/ui/Variables.vue'

const { t, te, locale } = useI18n()
const toast = inject('toast')

const props = defineProps({
  server: { type: Object, required: true }
})

const loaded = ref(false)
const vars = ref({})
const flags = ref({})
const anyItems = computed(() => Object.keys(vars.value).length > 0 || Object.keys(flags.value).length > 0)

onMounted(async () => {
  if (props.server.hasScope('server.definition.view')) {
    vars.value = (await props.server.getDefinition())
  } else if (props.server.hasScope('server.data.view')) {
    vars.value = (await props.server.getData()) || {}
  }
  if (props.server.hasScope('server.flags.view'))
    flags.value = (await props.server.getFlags()) || {}
  loaded.value = true
})

async function save() {
  const data = {}
  Object.keys(vars.value.data || {}).map(name => {
    data[name] = vars.value.data[name].value
  })
  if (props.server.hasScope('server.data.edit.admin')) {
    await props.server.adminUpdateData(data)
  } else if (props.server.hasScope('server.data.edit')) {
    await props.server.updateData(data)
  }
  if (props.server.hasScope('server.flags.edit'))
    await props.server.setFlags(flags.value)
  toast.success(t('servers.SettingsSaved'))
}

function getFlagHint(name) {
  if (te(`servers.flags.hint.${name}`, locale))
    return t(`servers.flags.hint.${name}`)
}
</script>

<template>
  <section class="card server-settings">
    <div class="card-header">
      <h2 class="card-title" v-text="t('servers.Settings')" />
    </div>
    <div v-if="!loaded" class="stack" aria-busy="true">
      <span v-for="i in 3" :key="i" class="skeleton" style="height: 3rem" />
    </div>
    <template v-else>
      <variables v-model="vars" class="settings-variables" :disabled="!server.hasScope('server.data.edit')" />
      <template v-if="Object.keys(flags).length > 0">
        <h3 class="section-title" v-text="t('servers.FlagsHeader')" />
        <div class="settings-flags">
          <div v-for="(_, name) in flags" :key="name">
            <toggle v-model="flags[name]" :disabled="!server.hasScope('server.flags.edit')" :label="t(`servers.flags.${name}`)" :hint="getFlagHint(name)" />
          </div>
        </div>
      </template>
      <div v-if="!anyItems" class="empty-state">
        <icon name="settings" />
        <p v-text="t('servers.NoSettings')" />
      </div>
      <div v-else class="form-actions">
        <btn color="primary" @click="save()"><icon name="save" />{{ t('servers.SaveSettings') }}</btn>
      </div>
    </template>
  </section>
</template>
