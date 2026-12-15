<script setup>
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import GameBanner from '@/components/server/GameBanner.vue'
import { filterRepos, runsSomewhere } from '@/utils/serverCreate'

// Step 1 of creating a server: pick the game. Templates are tiles with the
// game's banner, grouped by repository; templates no node can run sit in a
// closed section at the end.
const props = defineProps({
  repos: { type: Array, default: () => [] },
  loaded: { type: Boolean, default: false },
  features: { type: Object, default: () => ({}) },
  selected: { type: Object, default: null }
})

const emit = defineEmits(['pick'])
const { t } = useI18n()
const query = ref('')
const search = ref(null)
const showUnsupported = ref(false)

const split = computed(() => {
  const ok = []
  const unsupported = []
  for (const repo of filterRepos(props.repos, query.value)) {
    const yes = repo.templates.filter(tpl => runsSomewhere(tpl, props.features))
    const no = repo.templates.filter(tpl => !runsSomewhere(tpl, props.features))
    if (yes.length) ok.push({ ...repo, templates: yes })
    if (no.length) unsupported.push({ ...repo, templates: no })
  }
  return { ok, unsupported }
})
const unsupportedCount = computed(() => split.value.unsupported.reduce((n, r) => n + r.templates.length, 0))
const total = computed(() => split.value.ok.reduce((n, r) => n + r.templates.length, 0))
const showRepoNames = computed(() => props.repos.filter(r => (r.templates || []).length > 0).length > 1)

function isSelected(repo, tpl) {
  return !!props.selected && props.selected.repo === repo.id && props.selected.name === tpl.name
}

function banner(tpl) {
  return { icon: tpl.name, type: tpl.type }
}

onMounted(() => {
  if (search.value && window.matchMedia && window.matchMedia('(min-width: 768px)').matches) search.value.focus()
})
</script>

<template>
  <div class="create-step-body template-step">
    <div class="create-step-head">
      <div class="create-step-heading">
        <h2 class="create-step-title" v-text="t('servers.create.PickGame')" />
        <p class="create-step-desc" v-text="loaded ? t('servers.create.TemplatesAvailable', { n: total }, total) : t('common.Loading')" />
      </div>
      <label class="search-input">
        <icon name="search" />
        <span class="sr-only" v-text="t('templates.SearchPlaceholder')" />
        <input ref="search" v-model="query" type="search" :placeholder="t('templates.SearchPlaceholder')" @keydown.escape="query = ''" />
      </label>
    </div>

    <ul v-if="!loaded" class="template-tiles" aria-busy="true">
      <li v-for="i in 8" :key="i"><span class="skeleton template-tile-skeleton" /></li>
    </ul>
    <p v-else-if="split.ok.length === 0 && split.unsupported.length === 0" class="create-empty">
      <icon name="no-results" />{{ t('common.NoResults') }}
    </p>

    <section v-for="repo in split.ok" :key="repo.id" class="create-repo">
      <h3 v-if="showRepoNames" class="create-repo-name" v-text="repo.name" />
      <ul class="template-tiles" role="list">
        <li v-for="tpl in repo.templates" :key="tpl.name">
          <button
            type="button"
            :class="['template-tile', isSelected(repo, tpl) ? 'is-selected' : '']"
            :aria-pressed="isSelected(repo, tpl)"
            :title="tpl.display"
            @click="emit('pick', repo.id, tpl.name)"
          >
            <game-banner :server="banner(tpl)">
              <span v-if="isSelected(repo, tpl)" class="template-tile-check"><icon name="check" /></span>
              <span class="template-tile-name" v-text="tpl.display || tpl.name" />
              <span class="template-tile-type" v-text="tpl.type" />
            </game-banner>
          </button>
        </li>
      </ul>
    </section>

    <div v-if="loaded && unsupportedCount > 0" class="create-incompatible">
      <button type="button" class="create-incompatible-toggle" :aria-expanded="showUnsupported" @click="showUnsupported = !showUnsupported">
        <icon :name="showUnsupported ? 'down' : 'chevron-right'" />
        <span v-text="t('servers.create.Unsupported')" />
        <span class="create-incompatible-count" v-text="unsupportedCount" />
      </button>
      <template v-if="showUnsupported">
        <p class="create-incompatible-desc" v-text="t('servers.create.UnsupportedHint')" />
        <section v-for="repo in split.unsupported" :key="repo.id" class="create-repo">
          <h3 v-if="showRepoNames" class="create-repo-name" v-text="repo.name" />
          <ul class="template-tiles" role="list">
            <li v-for="tpl in repo.templates" :key="tpl.name">
              <span class="template-tile is-disabled" :title="tpl.display">
                <game-banner :server="banner(tpl)">
                  <span class="template-tile-name" v-text="tpl.display || tpl.name" />
                  <span class="template-tile-type" v-text="tpl.type" />
                </game-banner>
              </span>
            </li>
          </ul>
        </section>
      </template>
    </div>
  </div>
</template>
