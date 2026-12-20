<script setup>
// overflow menu for one network server (proxy card, inventory row): the
// detail sheet, the server page, adding it to proxies, another like it and
// leaving it out of the network screen; panel admins can also move it to
// another node
import { computed, inject } from 'vue'
import { useRouter } from 'vue-router'
import ContextMenu from '@/components/ui/ContextMenu.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { canSpinAgain, spinAgainRoute } from '@/utils/networkCreate'
import { missingProxies } from '@/utils/networkProxyAdd'
const props = defineProps({ server: { type: Object, required: true } })
const emit = defineEmits(['open'])
const { l, exclude, has, edit, overview } = inject('network')
const router = useRouter()
const actions = computed(() => [
  { label: l('details'), icon: 'general', action: () => emit('open', props.server, '') },
  { label: l('openServer'), icon: 'server', action: () => router.push('/servers/view/' + (props.server.slug || props.server.serverId)) },
  ...(edit && missingProxies(props.server, overview.value?.proxies || []).length
    ? [{ label: l('addToProxy') + '…', icon: 'plus', action: () => emit('open', props.server, 'proxy') }]
    : []),
  ...(canSpinAgain(props.server, has)
    ? [{ label: l('createAnother'), icon: 'duplicate', action: () => router.push(spinAgainRoute(props.server)) }]
    : []),
  ...(edit && has('admin') ? [{ label: l('moveAction'), icon: 'node', action: () => emit('open', props.server, 'move') }] : []),
  ...(edit ? [{ label: l('excludeAction'), icon: 'eye-off', class: 'danger', action: () => exclude(props.server) }] : [])
])
</script>
<template>
  <span class="server-menu" @click.stop>
    <ContextMenu :title="server.name" :actions="actions">
      <template #activator="menu">
        <Btn variant="icon" :aria-label="l('moreActions')" @click.stop="menu.onClick">
          <Icon name="menu" />
        </Btn>
      </template>
    </ContextMenu>
  </span>
</template>
