<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TextField from '@/components/ui/TextField.vue'
import { normalizeQuery } from '@/utils/serverList'

const { t } = useI18n()
const api = inject('api')
const events = inject('events')
const templatesLoaded = ref(false)
const templatesByRepo = ref([])
const firstEntry = ref(null)
const addingRepo = ref(false)
const currentRepo = ref({name: '', url: '', branch: ''})
const query = ref('')
const router = useRouter()

// repos with their templates filtered by the search box; repos without a
// match are hidden while searching
const filteredRepos = computed(() => {
  const q = normalizeQuery(query.value)
  if (!q) return templatesByRepo.value
  return templatesByRepo.value
    .map(repo => ({ ...repo, templates: (repo.templates || []).filter(tpl => [tpl.display, tpl.name, tpl.type].join(' ').toLowerCase().indexOf(q) !== -1) }))
    .filter(repo => repo.templates.length > 0)
})

onMounted(async () => {
  loadTemplates()
})

async function loadTemplates() {
  templatesLoaded.value = false
  const templates = await api.template.listAllTemplates()
  templatesByRepo.value = templates.sort((a, b) => a.id > b.id)
  templatesLoaded.value = true
}

function setFirstEntry(ref) {
  if (!firstEntry.value) firstEntry.value = ref
}

function focusList() {
  firstEntry.value.$el.focus()
}

function removeRepo(repo) {
  events.emit(
    'confirm',
    t('templates.ConfirmDeleteRepo', { name: repo.name }),
    {
      text: t('templates.DeleteRepo'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.template.deleteRepo(repo.id)
        await loadTemplates()
      }
    },
    {
      color: 'primary'
    }
  )
}

async function addRepo() {
  await api.template.addRepo({...currentRepo.value, isLocal: false, id: 2})
  resetAddRepo()
  await loadTemplates()
}

function resetAddRepo() {
  currentRepo.value = {name: '', url: '', branch: ''}
  addingRepo.value = false
}

function canAddRepo() {
  if (!currentRepo.value.name || currentRepo.value.name === '') return false
  if (!currentRepo.value.url || currentRepo.value.url === '') return false
  return true
}
</script>

<template>
  <div class="page templatelist-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('templates.Templates')" />
        <p class="page-description" v-text="t('templates.ListDescription')" />
      </div>
      <div class="page-actions">
        <btn v-if="templatesLoaded && $api.auth.hasScope('templates.repo.create')" @click="addingRepo = true"><icon name="repo" />{{ t('templates.AddRepo') }}</btn>
        <btn v-if="$api.auth.hasScope('templates.local.edit')" v-hotkey="'c'" color="primary" @click="router.push({ name: 'TemplateCreate' })"><icon name="plus" />{{ t('templates.New') }}</btn>
      </div>
    </div>

    <div class="list-toolbar" role="search">
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('templates.SearchPlaceholder')" />
        <input v-model="query" type="search" :placeholder="t('templates.SearchPlaceholder')" @keydown.escape="query = ''" />
      </label>
    </div>

    <div v-if="!templatesLoaded" class="card" aria-busy="true">
      <span class="skeleton" style="width: 30%; height: 1.25rem; margin-bottom: var(--space-4)" />
      <div class="server-collection">
        <span v-for="i in 6" :key="i" class="skeleton" style="height: 4rem" />
      </div>
    </div>
    <div v-else-if="filteredRepos.length === 0" class="card empty-state">
      <icon name="no-results" />
      <h2 class="empty-title" v-text="t('common.NoResults')" />
    </div>
    <div v-else v-hotkey="'l'" class="stack" @hotkey="focusList()">
      <section v-for="repo in filteredRepos" :key="repo.id" class="card template-repo">
        <div class="card-header template-repo-header">
          <span class="entity-icon"><icon :name="repo.isLocal ? 'template' : 'repo'" /></span>
          <h2 class="card-title name">{{ repo.name }}</h2>
          <span class="badge" v-text="(repo.templates || []).length" />
          <btn v-if="!repo.isLocal && $api.auth.hasScope('templates.repo.delete')" class="remove" variant="icon" :tooltip="t('templates.DeleteRepo')" :aria-label="t('templates.DeleteRepo')" @click="removeRepo(repo)"><icon name="remove" /></btn>
        </div>
        <div v-if="repo.error" class="template-repo-error alert error">
          {{(repo.error.code === 'ErrGeneric' && repo.error.msg) ? t(repo.error.msg) : t('errors.' + repo.error.code)}}
        </div>
        <ul v-if="(repo.templates || []).length > 0" class="template-grid">
          <li v-for="template in repo.templates" :key="template.name" class="template-tile">
            <router-link :ref="setFirstEntry" class="template" :to="{ name: 'TemplateView', params: { repo: repo.id, id: template.name } }">
              <span class="title truncate">{{ template.display }}</span>
              <span class="subline text-subtle truncate">{{ template.type }}</span>
            </router-link>
          </li>
        </ul>
        <p v-else-if="!repo.error" class="text-subtle" v-text="t('templates.NoTemplates')" />
      </section>
    </div>

    <overlay v-model="addingRepo" :title="t('templates.AddRepo')" closable class="server-name" @close="resetAddRepo()">
      <form class="actions" @submit.prevent="addRepo()">
        <text-field v-model="currentRepo.name" :label="t('templates.RepoName')" />
        <text-field v-model="currentRepo.url" :label="t('templates.RepoUrl')" />
        <text-field v-model="currentRepo.branch" :label="t('templates.RepoBranch')" />
        <div class="form-actions">
          <btn v-hotkey="'Escape'" color="error" @click="resetAddRepo()"><icon name="close" />{{ t('common.Cancel') }}</btn>
          <btn :disabled="!canAddRepo()" color="primary" @click="addRepo()"><icon name="save" />{{ t('templates.AddRepo') }}</btn>
        </div>
      </form>
    </overlay>
  </div>
</template>
