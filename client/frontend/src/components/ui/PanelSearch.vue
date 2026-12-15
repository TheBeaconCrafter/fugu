<script setup>
import { ref, inject, nextTick, onUnmounted, computed } from 'vue'
import { RouterLink } from 'vue-router'
import { nextResult, searchPanel } from '@/utils/panelSearch'
import { serverAddress } from '@/utils/format'
import { useI18n } from 'vue-i18n'
import Loader from './Loader.vue'
import TextField from './TextField.vue'
import { nodeDisplayName, serverRouteId } from '@/utils/identity'

const api = inject('api')
const { t } = useI18n()

let timeout = null

const active = ref(false)
const loading = ref(false)
const query = ref('')
const failed = ref(false)
const currIndex = ref(0)
const containerRef = ref(null)

const servers = ref([])
const templates = ref([])
const users = ref([])
const nodes = ref([])

const count = computed(() => servers.value.length + users.value.length + nodes.value.length +
  templates.value.reduce((sum, repo) => sum + repo.templates.length, 0))
let generation = 0

function cancel() {
  clearTimeout(timeout)
  generation++
  active.value = false
}

onUnmounted(cancel)

function close() {
  cancel()
  query.value = ''
  document.activeElement?.blur()
}

function input() {
  cancel()
  if (!query.value.trim()) return
  const request = generation
  timeout = setTimeout(async () => {
    loading.value = true
    failed.value = false
    active.value = true
    currIndex.value = 0
    try {
      const results = await searchPanel(api, query.value)
      if (request !== generation) return
      servers.value = results.servers
      users.value = results.users
      nodes.value = results.nodes
      templates.value = results.templates
    } catch {
      if (request === generation) failed.value = true
    } finally {
      if (request === generation) loading.value = false
    }
  }, 220)
}

function userIndex(i) {
  return servers.value.length + i
}

function nodeIndex(i) {
  return servers.value.length + users.value.length + i
}

function templateIndex(repo, i) {
  let offset = servers.value.length + users.value.length + nodes.value.length
  for (const group of templates.value) {
    if (group.id === repo.id) break
    offset += group.templates.length
  }
  return offset + i
}

function selectedLink() {
  return containerRef.value?.querySelector('.result.selected a')
}

async function move(delta) {
  if (!active.value || loading.value || failed.value || !count.value) return
  currIndex.value = nextResult(currIndex.value, delta, count.value)
  await nextTick()
  selectedLink()?.scrollIntoView({ block: 'nearest' })
}

function go() {
  if (active.value && !loading.value && !failed.value) selectedLink()?.click()
}
</script>

<template>
  <span class="global-search">
    <text-field v-model="query" v-hotkey="'/'" icon="search" :label="t('common.shell.Search')" @change="input()" @focus="input()" @blur="cancel()" @keydown.up.prevent="move(-1)" @keydown.down.prevent="move(1)" @keyup.enter="go()" @keyup.esc="close()" />
    <span v-if="!query" class="kbd search-shortcut" aria-hidden="true">/</span>
    <div v-if="active && loading" class="results">
      <loader />
    </div>
    <div v-else-if="active && failed" class="results" role="alert">
      <div class="no-results" v-text="t('common.shell.SearchFailed')" />
    </div>
    <div v-else-if="active" ref="containerRef" class="results" @mousedown.prevent>
      <div v-if="servers.length > 0" class="server-results">
        <h3 v-text="t('servers.Servers')" />
        <div v-for="(server, i) in servers" :key="server.id" :class="['result', currIndex === i ? 'selected' : '' ]">
          <router-link :to="{ name: 'ServerView', params: { id: serverRouteId(server) } }" @click="close()">
            <div :class="['server', `server-${(server.icon || 'none')}`]">
              <div class="title">{{ server.name }}</div>
              <div class="subline">{{ serverAddress(server) }} · {{ nodeDisplayName(server.node) }}</div>
            </div>
          </router-link>
        </div>
      </div>
      <div v-if="users.length > 0" class="user-results">
        <h3 v-text="t('users.Users')" />
        <div v-for="(user, i) in users" :key="user.id" :class="['result', currIndex === userIndex(i) ? 'selected' : '' ]">
          <router-link :to="{ name: 'UserView', params: { id: user.id } }" @click="close()">
            <div class="title">{{ user.username }}</div>
            <div class="subline">{{ user.email }}</div>
          </router-link>
        </div>
      </div>
      <div v-if="nodes.length > 0" class="node-results">
        <h3 v-text="t('nodes.Nodes')" />
        <div v-for="(node, i) in nodes" :key="node.id" :class="['result', currIndex === nodeIndex(i) ? 'selected' : '' ]">
          <router-link :to="{ name: 'NodeView', params: { id: node.id } }" @click="close()">
            <div class="title">{{ nodeDisplayName(node) }}</div>
            <div class="subline">{{ node.publicHost + ':' + node.publicPort }}</div>
          </router-link>
        </div>
      </div>
      <div v-if="templates.length > 0" class="template-results">
        <h3 v-text="t('templates.Templates')" />
        <div v-for="repo in templates" :key="repo.id">
          <h4 v-text="repo.name" />
          <div v-for="(template, i) in repo.templates" :key="template.name" :class="['result', currIndex === templateIndex(repo, i) ? 'selected' : '' ]">
            <router-link :to="{ name: 'TemplateView', params: { repo: repo.id, id: template.name } }" @click="close()">
              <div class="title">{{ template.display }}</div>
              <div class="subline">{{ template.name }}</div>
            </router-link>
          </div>
        </div>
      </div>
      <div v-if="!count" class="no-results" v-text="t('common.NoResults')" />
    </div>
  </span>
</template>
