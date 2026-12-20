<script setup>
import { ref, inject, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Ace from '@/components/ui/Ace.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '../ui/Loader.vue'
import Overlay from '@/components/ui/Overlay.vue'
import Tab from '@/components/ui/Tab.vue'
import Tabs from '@/components/ui/Tabs.vue'
import Move from './Move.vue'

import Variables from '@/components/template/Variables.vue'
import Install from '@/components/template/Install.vue'
import Hooks from '@/components/template/Hooks.vue'
import RunConfig from '@/components/template/RunConfig.vue'
import ServerEnvironment from '@/components/template/ServerEnvironment.vue'

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const router = useRouter()

const props = defineProps({
  server: { type: Object, required: true }
})

const def = ref({})
const edit = ref("")
const editorOpen = ref(false)
const serverJson = ref(null)
const deleting = ref(false)
// Fugu: moving to another node is for panel admins only (docs/features/server-move.md)
const canMove = api.auth.hasScope('admin')

function editDefinition() {
  edit.value = JSON.stringify(def.value, undefined, 4)
  editorOpen.value = true
}

function cancelEdit() {
  editorOpen.value = false
}

function saveDefinition() {
  editorOpen.value = false
  const edited = JSON.parse(edit.value)
  props.server.updateDefinition(edited)
  toast.success(t('settings.Saved'))
  def.value = edited
}

function deleteServer(skipNode = false) {
  events.emit(
    'confirm',
    t(skipNode ? 'servers.ConfirmForceDelete' : 'servers.ConfirmDelete', { name: props.server.name }),
    {
      text: t(skipNode ? 'servers.ForceDelete' : 'servers.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        deleting.value = true
        await props.server.delete(skipNode)
        toast.success(t('servers.Deleted'))
        // delay 500ms to prevent running into sqlite dbs still being locked
        setTimeout(() => {router.push({ name: 'ServerList' })}, 500)
      }
    },
    {
      color: 'primary'
    }
  )
}

function definitionTabChanged(newTab) {
  if (newTab === 'json' && serverJson.value) serverJson.value.refresh()
}

onMounted(async () => {
  if (props.server.hasScope('server.definition.view'))
    def.value = await props.server.getDefinition()
})
</script>

<template>
  <div class="admin stack">
    <section v-if="server.hasScope('server.definition.view')" class="card admin-row">
      <div class="card-header">
        <div class="card-heading">
          <h2 class="card-title" v-text="t('servers.EditDefinition')" />
          <p class="card-subtitle" v-text="t('servers.DefinitionDescription')" />
        </div>
        <btn v-hotkey="'a e'" class="header-action" @click="editDefinition()"><icon name="edit" />{{ t('servers.EditDefinition') }}</btn>
      </div>
    </section>
    <move v-if="canMove" :server="server" />
    <section v-if="server.hasScope('server.delete')" class="card admin-row danger-zone">
      <div class="card-header">
        <div class="card-heading">
          <h2 class="card-title" v-text="t('servers.DangerZone')" />
          <p class="card-subtitle" v-text="t('servers.DeleteDescription')" />
        </div>
        <div class="header-actions">
          <btn color="error" variant="text" @click="deleteServer(true)">{{ t('servers.ForceDelete') }}</btn>
          <btn color="error" @click="deleteServer()"><icon name="remove" />{{ t('servers.Delete') }}</btn>
        </div>
      </div>
    </section>

    <overlay v-model="editorOpen" class="server-definition">
      <tabs @tabChanged="definitionTabChanged">
        <tab id="variables" :title="t('templates.Variables')" icon="variables" hotkey="t v">
          <variables v-model="edit" />
        </tab>
        <tab id="install" :title="t('templates.Install')" icon="install" hotkey="t i">
          <install v-model="edit" />
        </tab>
        <tab id="run" :title="t('templates.RunConfig')" icon="start" hotkey="t r">
          <run-config v-model="edit" />
        </tab>
        <tab id="hooks" :title="t('templates.Hooks')" icon="hooks" hotkey="t h">
          <hooks v-model="edit" />
        </tab>
        <tab id="environment" :title="t('templates.Environment')" icon="environment" hotkey="t e">
          <server-environment v-model="edit" />
        </tab>
        <tab id="json" :title="t('templates.Json')" icon="json" hotkey="t j">
          <ace id="server-json" ref="serverJson" v-model="edit" class="server-json-editor" mode="json" />
        </tab>
      </tabs>
      <div class="actions form-actions">
        <btn v-hotkey="'Escape'" @click="cancelEdit()"><icon name="close" />{{ t('common.Cancel') }}</btn>
        <btn :disabled="!server.hasScope('server.definition.edit')" color="primary" @click="saveDefinition()"><icon name="save" />{{ t('common.Save') }}</btn>
      </div>
    </overlay>

    <overlay v-model="deleting" class="deleting">
      <loader :text="t('servers.Deleting')" />
    </overlay>
  </div>
</template>
