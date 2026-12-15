<script setup>
import { ref, computed, inject, onMounted, watch } from 'vue'
import { useRoute, useRouter, onBeforeRouteLeave } from 'vue-router'
import { useI18n } from 'vue-i18n'

import General from '@/components/template/General.vue'
import Variables from '@/components/template/Variables.vue'
import Install from '@/components/template/Install.vue'
import Hooks from '@/components/template/Hooks.vue'
import RunConfig from '@/components/template/RunConfig.vue'
import Environment from '@/components/template/Environment.vue'

import Ace from '@/components/ui/Ace.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import Tabs from '@/components/ui/Tabs.vue'
import Tab from '@/components/ui/Tab.vue'
import TemplateGameIcon from '@/components/template/TemplateGameIcon.vue'

const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

let unmodified = null
const template = ref(null)
const valid = ref({
  general: true,
  run: true
})
const ace = ref(null)
const pageTitle = inject('pageTitle', null)
// name and type of the template for the header and its game icon
const parsed = computed(() => {
  try {
    return JSON.parse(template.value) || {}
  } catch {
    return {}
  }
})

const displayName = computed(() => {
  try {
    return JSON.parse(template.value).display || route.params.id
  } catch {
    return route.params.id
  }
})

onBeforeRouteLeave(() => {
  if (unmodified === template.value) {
    return true
  } else {
    return new Promise((resolve) => {
      events.emit(
        'confirm',
        t('common.ConfirmLeave'),
        {
          text: t('common.Discard'),
          icon: 'remove',
          color: 'error',
          action: () => { resolve(true) }
        },
        {
          color: 'primary',
          action: () => { resolve(false) }
        }
      )
    })
  }
})

onMounted(async () => {
  const res = await api.template.get(route.params.repo, route.params.id)
  delete res.readme
  if (!res.environment) res.environment = {}
  if (!res.supportedEnvironments) res.supportedEnvironments = []
  template.value = JSON.stringify(res, undefined, 4)
  setTimeout(() => {
    unmodified = template.value
  }, 50)
})

watch(displayName, name => { if (pageTitle && template.value) pageTitle.value = name })

async function deleteTemplate() {
  if (!canDelete()) return
  events.emit(
    'confirm',
    t('templates.ConfirmDelete', { name: JSON.parse(template.value).display }),
    {
      text: t('templates.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.template.delete(route.params.id)
        toast.success(t('templates.Deleted'))
        router.push({ name: 'TemplateList' })
      }
    },
    {
      color: 'primary'
    }
  )
}

function canDelete() {
  return route.params.repo === '0'
}

async function save() {
  if (!canSave()) return
  const data = template.value
  await api.template.save(route.params.id, data)
  // update the clean state to prevent confirmation popup
  // on leave despite no unsaved changes existing
  unmodified = data
  toast.success(t('templates.Saved'))
}

function canSave() {
  if (route.params.repo !== '0') return false
  return Object.values(valid.value).filter(e => e === false).length === 0
}

function createLocalCopy() {
  const t = JSON.parse(template.value)
  delete t.name
  sessionStorage.setItem('copiedTemplate', JSON.stringify(t))
  router.push({ name: 'TemplateCreate', query: { 'copy': true } })
}

function tabChanged(newTab) {
  if (newTab === 'json' && ace.value) ace.value.refresh()
}
</script>

<template>
  <div class="page template-page">
    <router-link class="page-back" :to="{ name: 'TemplateList' }"><icon name="back" />{{ t('templates.Templates') }}</router-link>
    <div class="page-header">
      <div class="page-heading template-heading">
        <template-game-icon class="template-heading-icon" :template="{ name: route.params.id, type: parsed.type }" />
        <div class="template-heading-text">
          <h1 class="page-title">
            <span v-if="template" v-text="displayName" />
            <span v-else class="skeleton" style="width: 14rem; height: 1.25rem; display: inline-block" />
          </h1>
          <p class="page-description">
            <span v-text="route.params.id" />
            <template v-if="parsed.type"> · {{ parsed.type }}</template>
          </p>
        </div>
      </div>
      <div v-if="template && route.params.repo === '0'" class="page-actions">
        <btn color="error" :disabled="!canDelete()" @click="deleteTemplate()"><icon name="remove" />{{ t('templates.Delete') }}</btn>
        <btn color="primary" :disabled="!canSave()" @click="save()"><icon name="save" />{{ t('templates.Save') }}</btn>
      </div>
    </div>
    <div v-if="template && route.params.repo !== '0'" class="template-notice">
      <icon name="general" />
      <span class="template-notice-text" v-text="t('templates.EditLocalOnly')" />
      <btn @click="createLocalCopy()"><icon name="copy" />{{ t('templates.CreateLocalCopy') }}</btn>
    </div>
    <div class="templateview template-editor">
      <loader v-if="!template" />
      <tabs v-else anchors @tabChanged="tabChanged">
        <tab id="general" :title="t('templates.General')" icon="general" hotkey="t g">
          <general v-model="template" @valid="valid.general = $event" />
        </tab>
        <tab id="variables" :title="t('templates.Variables')" icon="variables" hotkey="t v">
          <variables v-model="template" />
        </tab>
        <tab id="install" :title="t('templates.Install')" icon="install" hotkey="t i">
          <install v-model="template" />
        </tab>
        <tab id="run" :title="t('templates.RunConfig')" icon="start" hotkey="t r">
          <run-config v-model="template" @valid="valid.run = $event" />
        </tab>
        <tab id="hooks" :title="t('templates.Hooks')" icon="hooks" hotkey="t h">
          <hooks v-model="template" />
        </tab>
        <tab id="environment" :title="t('templates.Environment')" icon="environment" hotkey="t e">
          <environment v-model="template" />
        </tab>
        <tab id="json" :title="t('templates.Json')" icon="json" hotkey="t j">
          <Ace id="template-json" ref="ace" v-model="template" class="template-json-editor" mode="json" />
        </tab>
      </tabs>
    </div>
  </div>
</template>
