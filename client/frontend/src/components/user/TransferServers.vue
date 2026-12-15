<script setup>
import { ref, computed, inject, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import { pickerCandidates, transferSummary } from '@/utils/userTransfer'

// Part of the delete dialogs: lists the servers the users being deleted can
// reach and asks whether their access moves to another account (searchable
// picker) or is removed with them. v-model: { mode: 'transfer' | 'drop',
// target: user | null }; the parent turns it into the transferTo parameter.
const props = defineProps({
  users: { type: Array, required: true },
  modelValue: { type: Object, default: () => ({ mode: 'transfer', target: null }) }
})
const emit = defineEmits(['update:modelValue'])
const api = inject('api')
const { t } = useI18n()

const canView = api.auth.hasScope('users.perms.view')
const canMove = api.auth.hasScope('users.perms.edit')
const canSearch = api.auth.hasScope('users.info.search')

const accessById = ref({})
const loading = ref(canView)
const summary = computed(() => transferSummary(props.users, accessById.value))
const multi = computed(() => props.users.length > 1)
// nothing shared directly: the dialog stays a plain delete
const nothingToMove = computed(() => canView && !loading.value && summary.value.missing === 0 && summary.value.servers.length === 0)
const showChoice = computed(() => canMove && !nothingToMove.value)

const query = ref('')
const results = ref([])
const searching = ref(false)
const searchFailed = ref(false)
let timer = null
let seq = 0

const excludeIds = computed(() => props.users.map(u => u.id))
const candidates = computed(() => pickerCandidates(results.value, excludeIds.value))

function update(patch) {
  emit('update:modelValue', { ...props.modelValue, ...patch })
}

async function loadAccess() {
  if (!canView) return
  loading.value = true
  const map = {}
  // a few at a time, a bulk selection can be long
  const queue = props.users.slice()
  async function worker() {
    while (queue.length) {
      const u = queue.shift()
      try {
        map[u.id] = await api.user.getServerAccess(u.id)
      } catch {
        map[u.id] = null
      }
    }
  }
  await Promise.all([worker(), worker(), worker(), worker()])
  accessById.value = map
  loading.value = false
}

async function search() {
  if (!canSearch) return
  const mine = ++seq
  searching.value = true
  searchFailed.value = false
  try {
    const res = await api.user.searchDetails({ q: query.value.trim(), limit: 8, sort: 'username' })
    if (mine === seq) results.value = (res && res.users) || []
  } catch {
    if (mine === seq) searchFailed.value = true
  } finally {
    if (mine === seq) searching.value = false
  }
}

watch(query, () => {
  clearTimeout(timer)
  timer = setTimeout(search, 200)
})

// "drop" when there is nothing to move, so the delete button is not held back
watch(nothingToMove, v => { if (v && props.modelValue.mode !== 'drop') update({ mode: 'drop', target: null }) })

onMounted(() => {
  if (!canMove && props.modelValue.mode !== 'drop') update({ mode: 'drop', target: null })
  loadAccess()
  if (canMove) search()
})
onUnmounted(() => clearTimeout(timer))
</script>

<template>
  <div class="transfer-servers">
    <div v-if="canView" class="field">
      <span class="field-label">
        {{ t('users.transfer.Servers') }}
        <span v-if="!loading" class="field-count" v-text="t('users.transfer.ServerCount', { n: summary.distinct }, summary.distinct)" />
      </span>
      <ul v-if="loading" class="transfer-list" aria-busy="true">
        <li v-for="i in 2" :key="i" class="transfer-row"><span class="skeleton" style="width: 45%" /></li>
      </ul>
      <p v-else-if="nothingToMove" class="field-hint" v-text="t('users.transfer.NoServers', { n: users.length }, users.length)" />
      <ul v-else-if="summary.servers.length" class="transfer-list">
        <li v-for="s in summary.servers" :key="s.key" class="transfer-row">
          <span class="transfer-server truncate" :title="s.serverId" v-text="s.serverName" />
          <span v-if="s.nodeName" class="transfer-node truncate" v-text="s.nodeName" />
          <span v-if="multi" class="transfer-owner truncate" v-text="s.username" />
        </li>
      </ul>
      <p v-if="!loading && summary.missing" class="field-hint" v-text="t('users.transfer.SomeMissing', { n: summary.missing }, summary.missing)" />
      <p v-if="summary.allServers.length" class="field-hint" v-text="t('users.transfer.AllServersNote', { names: summary.allServers.join(', ') })" />
    </div>

    <div v-if="showChoice" class="field">
      <span class="field-label" v-text="t('users.transfer.Question', { n: users.length }, users.length)" />
      <div class="segmented" role="radiogroup" :aria-label="t('users.transfer.Question', { n: users.length }, users.length)">
        <button v-for="m in ['transfer', 'drop']" :key="m" type="button" role="radio" :aria-checked="modelValue.mode === m" :class="['segment', modelValue.mode === m ? 'active' : '']" @click="update({ mode: m })" v-text="t('users.transfer.mode.' + m)" />
      </div>

      <template v-if="modelValue.mode === 'transfer'">
        <div v-if="modelValue.target" class="picked-user">
          <user-avatar :name="modelValue.target.username" :email="modelValue.target.email" :avatar="modelValue.target.avatar" :size="24" />
          <span class="picked-text">
            <span class="picked-name truncate" v-text="modelValue.target.username" />
            <span class="picked-sub truncate" v-text="modelValue.target.email" />
          </span>
          <btn variant="text" @click="update({ target: null })">{{ t('users.transfer.Change') }}</btn>
        </div>
        <div v-else class="user-picker">
          <label class="search-input">
            <icon name="search" />
            <span class="sr-only" v-text="t('users.transfer.SearchUser')" />
            <input v-model="query" type="search" autocomplete="off" :placeholder="t('users.transfer.SearchUser')" />
          </label>
          <ul class="picker-results" role="listbox" :aria-label="t('users.transfer.SearchUser')" :aria-busy="searching">
            <li v-for="u in candidates" :key="u.id">
              <button type="button" role="option" :aria-selected="false" class="picker-option" @click="update({ target: u })">
                <user-avatar :name="u.username" :email="u.email" :avatar="u.avatar" :size="24" />
                <span class="picked-text">
                  <span class="picked-name truncate" v-text="u.username" />
                  <span class="picked-sub truncate" v-text="u.email" />
                </span>
              </button>
            </li>
            <li v-if="!searching && !searchFailed && candidates.length === 0" class="picker-empty" v-text="t('users.transfer.NoMatches')" />
            <li v-if="searchFailed" class="picker-empty" v-text="t('users.transfer.SearchFailed')" />
          </ul>
        </div>
        <span class="field-hint" v-text="t('users.transfer.TransferHint')" />
      </template>
      <span v-else class="field-hint" v-text="t('users.transfer.DropHint', { n: users.length }, users.length)" />
    </div>
  </div>
</template>
