<script setup>
import { ref, computed, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import markdown from '@/utils/markdownLazy.js'
import TemplateGameIcon from '@/components/template/TemplateGameIcon.vue'
import { normalizeQuery } from '@/utils/serverList'

const { t } = useI18n()
const api = inject('api')
const emit = defineEmits(['selected', 'back'])
const templatesByRepo = ref([])
const incompatibleTemplates = ref([])
const showing = ref(false)
const currentTemplate = ref({})
const loaded = ref(false)
const query = ref('')
const showIncompatible = ref(false)

function matches(template, q) {
  return [template.display, template.name, template.type].join(' ').toLowerCase().indexOf(q) !== -1
}

// compatible templates per repository, filtered by the search box
const filteredRepos = computed(() => {
  const q = normalizeQuery(query.value)
  if (!q) return templatesByRepo.value
  return templatesByRepo.value
    .map(repo => ({ ...repo, templates: repo.templates.filter(tpl => matches(tpl, q)) }))
    .filter(repo => repo.templates.length > 0)
})

const incompatibleCount = computed(() => incompatibleTemplates.value
  .reduce((n, repo) => n + repo.arch.length + repo.os.length + repo.env.length, 0))

const props = defineProps({
  arch: { type: String, required: true },
  env: { type: String, required: true },
  os: { type: String, required: true }
})

function templateEnvMatches(template) {
  if (!Array.isArray(template.supportedEnvironments)) {
    if (!template.environment) return false // neither supported nor default env defined, ignore
    template.supportedEnvironments = [template.environment]
  }
  if (template.supportedEnvironments.filter(e => e.type === props.env).length > 0) return true
  return false
}

function templateOsMatches(template) {
  if (!template.requirements || !template.requirements.os) return true
  return template.requirements.os === props.os
}

function templateArchMatches(template) {
  if (!template.requirements || !template.requirements.arch) return true
  return template.requirements.arch === props.arch
}

async function load() {
  const repos = await api.template.listAllTemplates()
  const compatible = []
  const incompatible = []
  Object.keys(repos).sort((a, b) => repos[a].id > repos[b].id).map(repo => {
    if (repos[repo].templates.length === 0) return
    const templates = repos[repo].templates.filter(template => {
      return templateEnvMatches(template) &&
        templateOsMatches(template) &&
        templateArchMatches(template)
    })
    if (templates.length !== 0) compatible.push({ ...repos[repo], templates })
    if (templates.length !== repos[repo].templates.length) {
      incompatible.push({
        ...repos[repo],
        templates: undefined,
        arch: repos[repo].templates.filter(t => !templateArchMatches(t)),
        os: repos[repo].templates.filter(t => !templateOsMatches(t)),
        env: repos[repo].templates.filter(t => !templateEnvMatches(t))
      })
    }
  })
  templatesByRepo.value = compatible
  incompatibleTemplates.value = incompatible
  loaded.value = true
}

onMounted(async () => {
  load()
})

async function show(repo, template) {
  currentTemplate.value = await api.template.get(repo, template)
  if (currentTemplate.value.readme) {
    showing.value = true
  } else {
    // no readme, skip readme popup
    emit('selected', currentTemplate.value)
  }
}

function choice(confirm) {
  showing.value = false
  if (confirm) emit('selected', currentTemplate.value)
}
</script>

<template>
  <div class="card create-card select-template">
    <div class="create-card-head">
      <h2 class="create-card-title" v-text="t('servers.SelectTemplate')" />
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('templates.SearchPlaceholder')" />
        <input v-model="query" type="search" :placeholder="t('templates.SearchPlaceholder')" autofocus @keydown.escape="query = ''" />
      </label>
    </div>

    <ul v-if="!loaded" class="template-rows" aria-busy="true">
      <li v-for="i in 9" :key="i" class="template-row-skeleton"><span class="skeleton" /></li>
    </ul>
    <p v-else-if="filteredRepos.length === 0" class="create-empty" v-text="t('common.NoResults')" />
    <section v-for="repo in filteredRepos" :key="repo.id" class="create-repo">
      <h3 class="create-repo-name" v-text="repo.name" />
      <ul class="template-rows">
        <li v-for="template in repo.templates" :key="template.name">
          <button type="button" class="template-row" :title="template.display" @click="show(repo.id, template.name)">
            <template-game-icon :template="template" />
            <span class="template-row-name" v-text="template.display" />
            <span class="template-row-type" v-text="template.type" />
          </button>
        </li>
      </ul>
    </section>

    <div v-if="loaded && incompatibleCount > 0" class="create-incompatible">
      <button type="button" class="create-incompatible-toggle" :aria-expanded="showIncompatible" @click="showIncompatible = !showIncompatible">
        <icon :name="showIncompatible ? 'down' : 'chevron-right'" />
        <span>{{ t('servers.IncompatibleTemplates') }}</span>
        <span class="create-incompatible-count" v-text="incompatibleCount" />
      </button>
      <div v-if="showIncompatible">
        <p class="create-incompatible-desc" v-text="t('servers.IncompatibleTemplatesDescription')" />
        <section v-for="repo in incompatibleTemplates" :key="repo.id" class="create-repo">
          <h3 class="create-repo-name" v-text="repo.name" />
          <template v-for="reason in ['arch', 'os', 'env']" :key="reason">
            <div v-if="repo[reason].length > 0" class="create-incompatible-group">
              <h4 class="create-incompatible-reason" v-text="reason === 'arch' ? t('servers.IncompatibleArch', { arch }) : reason === 'os' ? t('servers.IncompatibleOs', { os }) : t('servers.IncompatibleEnv', { env })" />
              <ul class="template-rows">
                <li v-for="template in repo[reason]" :key="template.name">
                  <span class="template-row is-disabled" :title="template.display">
                    <template-game-icon :template="template" />
                    <span class="template-row-name" v-text="template.display" />
                    <span class="template-row-type" v-text="template.type" />
                  </span>
                </li>
              </ul>
            </div>
          </template>
        </section>
      </div>
    </div>

    <div class="create-actions">
      <btn @click="emit('back')"><icon name="back" />{{ t('common.Back') }}</btn>
    </div>

    <overlay v-model="showing" :title="currentTemplate.display" closable class="template-readme-overlay">
      <!-- eslint-disable-next-line vue/no-v-html -->
      <div dir="ltr" class="readme markdown" v-html="markdown(currentTemplate.readme)" />
      <div class="form-actions">
        <btn @click="choice(false)"><icon name="close" />{{ t('common.Cancel') }}</btn>
        <btn color="primary" @click="choice(true)"><icon name="check" />{{ t('servers.SelectThisTemplate') }}</btn>
      </div>
    </overlay>
  </div>
</template>
