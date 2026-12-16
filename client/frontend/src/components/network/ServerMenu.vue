<script setup>
// overflow menu for one network server (proxy card, inventory row)
import { inject } from 'vue'
import ContextMenu from '@/components/ui/ContextMenu.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
const props = defineProps({ server: { type: Object, required: true } })
const { l, exclude } = inject('network')
const actions = [{ label: l('excludeAction'), icon: 'eye-off', action: () => exclude(props.server) }]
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
