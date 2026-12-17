<script setup>
import { ref, computed, watch, onUnmounted } from 'vue'
import { RouterLink } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Pager from '@/components/ui/Pager.vue'
import UserAvatar from '@/components/user/UserAvatar.vue'
import { auditActor, auditDetailRows, auditSubline, auditTarget, auditTargetRoute, auditTargetTypeKey, describeUserAgent } from '@/utils/users'
import { formatDateTime, formatRelativeTime } from '@/utils/format'

// Audit log entries as a table with paging and a details drawer. The parent
// loads the data; this component only shows it. Used by views/AuditLog.vue
// and the audit tab of views/UserView.vue.
const props = defineProps({
  entries: { type: Array, default: () => [] },
  paging: { type: Object, default: () => ({}) },
  limit: { type: Number, default: 50 },
  loading: { type: Boolean, default: false },
  error: { type: Boolean, default: false },
  showActor: { type: Boolean, default: true },
  showTarget: { type: Boolean, default: true },
  // filter shortcuts in the drawer (actor, target, ip); off in the user tab
  filterable: { type: Boolean, default: false }
})
const emit = defineEmits(['update:page', 'update:limit', 'retry', 'filter'])
const { t, te, locale } = useI18n()

// actors without a picture (deleted users, clients, the system) get their initial
const NO_PICTURE = Object.freeze({ source: 'initials' })
const selected = ref(null)
const now = ref(Date.now())
const ticker = setInterval(() => { now.value = Date.now() }, 30000)
onUnmounted(() => clearInterval(ticker))

watch(() => props.entries, () => { selected.value = null })

function actionLabel(action) {
  const key = 'users.audit.action.' + String(action).replace(/\./g, '_')
  return te(key) ? t(key) : action
}

const detailRows = computed(() => selected.value ? auditDetailRows(selected.value.details) : [])

function actorName(entry) {
  if (entry.actorName || entry.actorClientId || (entry.actorType === 'user' && entry.actorId)) return auditActor(entry)
  return t('users.audit.actorType.' + (entry.actorType || 'anonymous'))
}

function phoneSubline(entry) {
  return auditSubline(props.showActor ? actorName(entry) : '', auditTarget(entry), relative(entry.createdAt))
}

function relative(date) {
  return formatRelativeTime(date, locale.value, now.value)
}

function open(entry) {
  selected.value = entry
}

function filterBy(kind) {
  const e = selected.value
  if (!e) return
  if (kind === 'actor') emit('filter', { actor: String(e.actorId) })
  if (kind === 'target') emit('filter', { targetType: e.targetType, targetId: String(e.targetId) })
  if (kind === 'ip') emit('filter', { ip: e.ip })
  if (kind === 'action') emit('filter', { action: e.action })
  selected.value = null
}

const colCount = computed(() => 3 + (props.showActor ? 1 : 0) + (props.showTarget ? 1 : 0))
</script>

<template>
  <div class="audit-table">
    <div class="card table-card">
      <table class="data-table audit-rows">
        <thead>
          <tr>
            <th scope="col" class="audit-time hide-sm" v-text="t('users.audit.Time')" />
            <th v-if="showActor" scope="col" class="audit-actor" v-text="t('users.audit.Actor')" />
            <th scope="col" v-text="t('users.audit.Action')" />
            <th v-if="showTarget" scope="col" class="hide-sm" v-text="t('users.audit.Target')" />
            <th scope="col" class="audit-ip hide-sm" v-text="t('users.audit.Ip')" />
          </tr>
        </thead>
        <tbody v-if="loading && entries.length === 0" aria-busy="true">
          <tr v-for="i in 6" :key="i">
            <td :colspan="colCount"><span class="skeleton" :style="{ width: (30 + (i * 13) % 50) + '%' }" /></td>
          </tr>
        </tbody>
        <tbody v-else-if="error">
          <tr class="empty-row">
            <td :colspan="colCount">
              <span class="inline-error"><icon name="offline-alert" />{{ t('users.audit.LoadError') }}</span>
              <btn variant="text" @click="emit('retry')">{{ t('users.Retry') }}</btn>
            </td>
          </tr>
        </tbody>
        <tbody v-else :class="{ 'is-refreshing': loading }">
          <tr
            v-for="entry in entries"
            :key="entry.id"
            :class="['audit-row', entry.success === false ? 'is-failed' : '']"
            tabindex="0"
            @click="open(entry)"
            @keydown.enter.prevent="open(entry)"
            @keydown.space.prevent="open(entry)"
          >
            <td class="audit-time hide-sm">
              <span class="value" :title="formatDateTime(entry.createdAt, locale)" v-text="relative(entry.createdAt)" />
            </td>
            <td v-if="showActor" class="audit-actor">
              <span class="audit-actor-line">
                <user-avatar :name="actorName(entry)" :avatar="entry.actorAvatar || NO_PICTURE" :size="20" />
                <span class="truncate audit-strong audit-actor-name" :title="actorName(entry)" v-text="actorName(entry)" />
              </span>
            </td>
            <td class="audit-action">
              <span class="audit-action-line">
                <span class="truncate audit-strong" :title="entry.action" v-text="actionLabel(entry.action)" />
                <span v-if="entry.success === false" class="badge badge-dot badge-error" v-text="t('users.audit.Failed')" />
              </span>
              <span class="cell-sub show-sm truncate" v-text="phoneSubline(entry)" />
            </td>
            <td v-if="showTarget" class="audit-target hide-sm">
              <span class="truncate" :title="auditTarget(entry)" v-text="auditTarget(entry) || '–'" />
            </td>
            <td class="audit-ip hide-sm"><span class="value" v-text="entry.ip || '–'" /></td>
          </tr>
          <tr v-if="entries.length === 0" class="empty-row">
            <td :colspan="colCount" v-text="t('users.audit.Empty')" />
          </tr>
        </tbody>
      </table>
    </div>
    <pager
      v-if="!error && (paging.total || 0) > 0"
      :paging="paging"
      :shown="entries.length"
      :limit="limit"
      :sizes="[25, 50, 100]"
      @update:page="emit('update:page', $event)"
      @update:limit="emit('update:limit', $event)"
    />

    <teleport to="#root">
      <div v-if="selected" class="drawer-backdrop" @click.self="selected = null">
        <aside v-hotkey="'Escape'" class="drawer" role="dialog" aria-modal="true" :aria-label="t('users.audit.Entry')" @hotkey="selected = null">
          <header class="drawer-header">
            <div class="drawer-heading">
              <h2 class="drawer-title" v-text="actionLabel(selected.action)" />
              <p class="drawer-subtitle" v-text="formatDateTime(selected.createdAt, locale)" />
            </div>
            <btn variant="icon" :tooltip="t('common.Close')" :aria-label="t('common.Close')" @click="selected = null"><icon name="close" /></btn>
          </header>
          <dl class="facts">
            <div class="fact">
              <dt v-text="t('users.audit.Result')" />
              <dd>
                <span v-if="selected.success === false" class="badge badge-dot badge-error" v-text="t('users.audit.Failed')" />
                <span v-else class="badge badge-dot badge-success" v-text="t('users.audit.Succeeded')" />
              </dd>
            </div>
            <div class="fact">
              <dt v-text="t('users.audit.ActionName')" />
              <dd class="truncate" :title="selected.action" v-text="selected.action" />
            </div>
            <div class="fact">
              <dt v-text="t('users.audit.Actor')" />
              <dd>
                <router-link v-if="selected.actorType === 'user' && selected.actorId" class="truncate" :to="{ name: 'UserView', params: { id: String(selected.actorId) } }" v-text="auditActor(selected)" />
                <span v-else class="truncate" v-text="auditActor(selected) || '–'" />
                <span class="fact-meta" v-text="t('users.audit.actorType.' + (selected.actorType || 'anonymous'))" />
              </dd>
            </div>
            <div v-if="selected.actorClientId" class="fact">
              <dt v-text="t('users.audit.Client')" />
              <dd class="truncate" v-text="selected.actorClientId" />
            </div>
            <div class="fact">
              <dt v-text="t('users.audit.Target')" />
              <dd>
                <router-link v-if="auditTargetRoute(selected)" class="truncate" :to="auditTargetRoute(selected)" v-text="auditTarget(selected)" />
                <span v-else class="truncate" v-text="auditTarget(selected) || '–'" />
                <span v-if="selected.targetType" class="fact-meta" v-text="te(auditTargetTypeKey(selected.targetType)) ? t(auditTargetTypeKey(selected.targetType)) : selected.targetType" />
              </dd>
            </div>
            <div class="fact">
              <dt v-text="t('users.audit.Ip')" />
              <dd class="value" v-text="selected.ip || '–'" />
            </div>
            <div v-if="selected.userAgent" class="fact">
              <dt v-text="t('users.audit.Device')" />
              <dd class="truncate" :title="selected.userAgent" v-text="describeUserAgent(selected.userAgent) || selected.userAgent" />
            </div>
          </dl>
          <template v-if="detailRows.length > 0">
            <h3 class="section-title" v-text="t('users.audit.Details')" />
            <dl class="facts">
              <div v-for="[key, text] in detailRows" :key="key" class="fact">
                <dt v-text="key" />
                <dd class="fact-wrap" v-text="text" />
              </div>
            </dl>
          </template>
          <div v-if="filterable" class="drawer-actions">
            <btn v-if="selected.actorType === 'user' && selected.actorId" @click="filterBy('actor')"><icon name="filter" />{{ t('users.audit.FilterActor') }}</btn>
            <btn v-if="selected.targetType && selected.targetId" @click="filterBy('target')"><icon name="filter" />{{ t('users.audit.FilterTarget') }}</btn>
            <btn @click="filterBy('action')"><icon name="filter" />{{ t('users.audit.FilterAction') }}</btn>
            <btn v-if="selected.ip" @click="filterBy('ip')"><icon name="filter" />{{ t('users.audit.FilterIp') }}</btn>
          </div>
        </aside>
      </div>
    </teleport>
  </div>
</template>
