<script setup>
import { ref, inject, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TextField from '@/components/ui/TextField.vue'
import Controls from './Controls.vue'
import CopyButton from './CopyButton.vue'
import GameBanner from './GameBanner.vue'
import StatusPill from './StatusPill.vue'
import useServerStatus from './useServerStatus'
import { serverAddress } from '@/utils/format'
import { nodeDisplayName } from '@/utils/identity'

const props = defineProps({
  server: { type: Object, required: true }
})

const emit = defineEmits(['status'])

const { t } = useI18n()
const pageTitle = inject('pageTitle', null)
const edit = ref(false)
const name = ref(props.server.name)
const displayName = ref(props.server.name)
const status = useServerStatus(props.server)
const address = serverAddress(props.server)

if (pageTitle) pageTitle.value = props.server.name

// the Server object is not reactive; keep a reactive copy of its identity
// that follows uploads and slug changes made in the settings tab
const identity = ref(pick(props.server))
function pick(s) {
  return { type: s.type, icon: s.icon, slug: s.slug, bannerUrl: s.bannerUrl, iconUrl: s.iconUrl, id: s.id }
}
const offIdentity = props.server.on('identity', () => { identity.value = pick(props.server) })
onUnmounted(() => offIdentity())

watch(status, s => emit('status', s), { immediate: true })

function startEdit() {
  name.value = displayName.value
  edit.value = true
}

async function updateName() {
  if (!name.value || name.value.trim() === '') return
  await props.server.updateName(name.value)
  displayName.value = props.server.name
  if (pageTitle) pageTitle.value = props.server.name
  edit.value = false
}
</script>

<template>
  <header class="card server-header">
    <game-banner :server="identity" size="header" class="server-header-banner">
      <status-pill v-if="server.hasScope('server.status')" class="banner-status" :status="status || 'loading'" />
      <div class="server-header-title">
        <h1 class="name" :title="displayName" v-text="displayName" />
        <btn v-if="server.hasScope('server.name.edit')" class="rename" variant="icon" :tooltip="t('servers.EditName')" :aria-label="t('servers.EditName')" @click="startEdit()"><icon name="edit" /></btn>
      </div>
      <span class="server-header-type">{{ server.type }}</span>
    </game-banner>
    <div class="server-header-bar">
      <div class="server-header-meta">
        <span v-if="address" class="address"><span class="sr-only" v-text="t('servers.Address')" /><span class="truncate">{{ address }}</span><copy-button :text="address" :label="t('servers.CopyAddress')" /></span>
        <span v-if="nodeDisplayName(server.node)" class="meta-item" :title="nodeDisplayName(server.node)"><icon name="node" /><span class="sr-only" v-text="t('servers.Node')" /><span class="truncate">{{ nodeDisplayName(server.node) }}</span></span>
        <span class="meta-item server-id" :title="identity.slug ? identity.slug + ' · ' + server.id : server.id">{{ identity.slug || server.id }}</span>
      </div>
      <controls :server="server" :status="status" />
    </div>
    <slot />
  </header>
  <overlay v-model="edit" :title="t('servers.EditName')" closable class="server-name">
    <form @submit.prevent="updateName()">
      <text-field v-model="name" autofocus :label="t('servers.Name')" />
      <div class="form-actions">
        <btn color="primary" :disabled="!name || name.trim() === ''" @click="updateName()"><icon name="save" />{{ t('common.Save') }}</btn>
      </div>
    </form>
  </overlay>
</template>
