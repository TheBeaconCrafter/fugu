<script setup>
import { ref, inject, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import AuditTable from '@/components/user/AuditTable.vue'

// What happened to this account, or what this person did.
const props = defineProps({
  user: { type: Object, required: true }
})
const { t } = useI18n()
const api = inject('api')
const router = useRouter()

const view = ref('target') // target | actor
const page = ref(1)
const limit = ref(25)
const entries = ref([])
const paging = ref({})
const loading = ref(true)
const loadError = ref(false)
let requestId = 0

function params() {
  const p = { page: page.value, limit: limit.value }
  if (view.value === 'actor') p.actor = props.user.id
  else {
    p.targetType = 'user'
    p.targetId = String(props.user.id)
  }
  return p
}

async function load() {
  const id = ++requestId
  loading.value = true
  loadError.value = false
  try {
    const data = await api.audit.search(params())
    if (id !== requestId) return
    entries.value = data.entries || []
    paging.value = data.paging || {}
  } catch {
    if (id === requestId) loadError.value = true
  } finally {
    if (id === requestId) loading.value = false
  }
}

function openFull() {
  const query = view.value === 'actor' ? { actor: String(props.user.id) } : { targetType: 'user', targetId: String(props.user.id) }
  router.push({ name: 'AuditLog', query })
}

watch(view, () => {
  page.value = 1
  entries.value = []
  load()
})

onMounted(load)
</script>

<template>
  <div class="stack-sections">
    <div class="list-toolbar">
      <div class="segmented" role="radiogroup" :aria-label="t('users.audit.Title')">
        <button v-for="v in ['target', 'actor']" :key="v" type="button" role="radio" :aria-checked="view === v" :class="['segment', view === v ? 'active' : '']" @click="view = v" v-text="t('users.audit.view.' + v)" />
      </div>
      <span class="toolbar-spacer" />
      <btn variant="text" @click="openFull()">{{ t('users.audit.OpenFull') }}<icon name="chevron-right" /></btn>
    </div>
    <audit-table
      :entries="entries"
      :paging="paging"
      :limit="limit"
      :loading="loading"
      :error="loadError"
      :show-actor="view === 'target'"
      :show-target="view === 'actor'"
      @retry="load()"
      @update:page="page = $event; load()"
      @update:limit="limit = $event; page = 1; load()"
    />
  </div>
</template>
