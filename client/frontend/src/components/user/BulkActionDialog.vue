<script setup>
import { ref, computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TransferServers from '@/components/user/TransferServers.vue'
import { BULK_ACTIONS, summarizeBulk } from '@/utils/users'
import { transferReady, transferTo } from '@/utils/userTransfer'

// Confirms a bulk action on the selected users, runs it and shows the
// result per user (the server applies the safety rules per entry).
const props = defineProps({
  action: { type: String, required: true },
  users: { type: Array, required: true },
  roles: { type: Array, default: () => [] },
  selfId: { type: Number, default: null }
})
const emit = defineEmits(['close', 'done'])
const api = inject('api')
const { t, te } = useI18n()

// the selection as it was when the dialog opened; the list behind it
// changes once the action ran
const targets = props.users.slice()
// your own account is skipped by the server; don't list its servers either
const deleteTargets = targets.filter(u => u.id !== props.selfId)
// nothing to ask when only your own account is selected
const transfer = ref({ mode: deleteTargets.length ? 'transfer' : 'drop', target: null })

const def = computed(() => BULK_ACTIONS.find(a => a.action === props.action) || {})
const reason = ref('')
const roleIds = ref([])
const mode = ref('merge')
const typed = ref('')
const running = ref(false)
const result = ref(null)

const count = computed(() => targets.length)
const names = computed(() => targets.slice(0, 6).map(u => u.username))
const more = computed(() => Math.max(0, count.value - names.value.length))
const includesSelf = computed(() => props.selfId != null && targets.some(u => u.id === props.selfId))
const selfMatters = computed(() => ['suspend', 'lock', 'delete'].includes(props.action))
const confirmWord = computed(() => t('users.bulk.DeleteWord'))

const canRun = computed(() => {
  if (running.value || count.value === 0) return false
  if (props.action === 'assignRoles' && roleIds.value.length === 0) return false
  if (props.action === 'delete' && typed.value.trim().toLowerCase() !== confirmWord.value.toLowerCase()) return false
  if (props.action === 'delete' && !transferReady(transfer.value)) return false
  return true
})

const summary = computed(() => result.value ? summarizeBulk(result.value) : null)
const nameById = computed(() => new Map(targets.map(u => [u.id, u.username])))

function errorText(code) {
  return te('errors.' + code) ? t('errors.' + code) : code
}

function toggleRole(id) {
  roleIds.value = roleIds.value.includes(id) ? roleIds.value.filter(r => r !== id) : [...roleIds.value, id]
}

async function run() {
  if (!canRun.value) return
  running.value = true
  try {
    const options = {}
    if (def.value.reason && reason.value.trim()) options.reason = reason.value.trim()
    if (props.action === 'assignRoles') {
      options.roleIds = roleIds.value
      options.mode = mode.value
    }
    if (props.action === 'delete' && transferTo(transfer.value)) options.transferTo = transferTo(transfer.value)
    result.value = await api.user.bulk(props.action, targets.map(u => u.id), options)
    emit('done', result.value)
  } finally {
    running.value = false
  }
}
</script>

<template>
  <overlay :model-value="true" :title="t('users.bulk.title.' + action, { n: count }, count)" closable class="bulk-dialog" @close="emit('close')">
    <div class="dialog-body">
      <template v-if="!summary">
        <p class="dialog-text" v-text="t('users.bulk.consequence.' + action, { n: count }, count)" />
        <p class="dialog-names">
          <span v-for="(n, i) in names" :key="n" class="dialog-name">{{ n }}<template v-if="i < names.length - 1 || more">, </template></span>
          <span v-if="more" class="text-muted" v-text="t('users.bulk.AndMore', { n: more }, more)" />
        </p>
        <p v-if="includesSelf && selfMatters" class="dialog-note"><icon name="info" />{{ t('users.bulk.SelfSkipped') }}</p>

        <label v-if="def.reason" class="field">
          <span class="field-label" v-text="t('users.security.Reason')" />
          <textarea v-model="reason" class="field-input" rows="2" maxlength="500" :placeholder="t('users.security.ReasonPlaceholder')" />
          <span class="field-hint" v-text="t('users.security.ReasonHint')" />
        </label>

        <template v-if="action === 'assignRoles'">
          <fieldset class="field">
            <legend class="field-label" v-text="t('users.roles.Roles')" />
            <p v-if="roles.length === 0" class="text-muted" v-text="t('users.roles.NoRoles')" />
            <label v-for="r in roles" :key="r.id" class="check-row">
              <input type="checkbox" class="row-check" :checked="roleIds.includes(r.id)" @change="toggleRole(r.id)" />
              <span class="check-text">
                <span class="check-title" v-text="r.name" />
                <span class="check-hint" v-text="t('users.roles.ScopeCount', { n: (r.scopes || []).length }, (r.scopes || []).length)" />
              </span>
            </label>
          </fieldset>
          <div class="field">
            <span class="field-label" v-text="t('users.roles.Mode')" />
            <div class="segmented" role="radiogroup" :aria-label="t('users.roles.Mode')">
              <button v-for="m in ['merge', 'replace']" :key="m" type="button" role="radio" :aria-checked="mode === m" :class="['segment', mode === m ? 'active' : '']" @click="mode = m" v-text="t('users.roles.mode.' + m)" />
            </div>
            <span class="field-hint" v-text="t('users.roles.modeHint.' + mode)" />
          </div>
        </template>

        <transfer-servers v-if="action === 'delete' && deleteTargets.length" v-model="transfer" :users="deleteTargets" />

        <label v-if="action === 'delete'" class="field">
          <span class="field-label" v-text="t('users.bulk.TypeToConfirm', { word: confirmWord })" />
          <input v-model="typed" class="field-input" type="text" autocomplete="off" @keydown.enter="run()" />
        </label>

        <div class="form-actions dialog-actions">
          <btn @click="emit('close')">{{ t('common.Cancel') }}</btn>
          <btn :color="def.destructive ? 'error' : 'primary'" :disabled="!canRun" @click="run()">
            <icon v-if="running" name="loading" spin />{{ t('users.bulk.run.' + action, { n: count }, count) }}
          </btn>
        </div>
      </template>

      <template v-else>
        <p class="dialog-text">
          <span v-text="t('users.bulk.ResultOk', { n: summary.succeeded }, summary.succeeded)" />
          <template v-if="summary.failed">, <span v-text="t('users.bulk.ResultFailed', { n: summary.failed }, summary.failed)" /></template>
        </p>
        <ul v-if="summary.errors.length" class="bulk-errors">
          <li v-for="e in summary.errors" :key="e.code">
            <span class="bulk-error-reason"><icon name="offline-alert" />{{ errorText(e.code) }}</span>
            <span class="bulk-error-names" v-text="e.ids.map(id => nameById.get(id) || '#' + id).join(', ')" />
          </li>
        </ul>
        <div class="form-actions dialog-actions">
          <btn color="primary" @click="emit('close')">{{ t('common.Close') }}</btn>
        </div>
      </template>
    </div>
  </overlay>
</template>
