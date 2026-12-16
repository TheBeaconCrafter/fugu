<script setup>
// Fugu: the confirmation of a Software tab change (docs/features/server-software.md). It plans the request,
// shows what changes in plain words, asks for a backup and when to restart, then starts the change.
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import Segmented from '@/components/ui/Segmented.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { planItems, samePlan, softwareErrorKey, withChoices } from '@/utils/serverSoftware'

const { t } = useI18n()

const props = defineProps({
  modelValue: { type: Boolean, required: true },
  server: { type: Object, required: true },
  // { request, title, confirm, kind: software|plugins|install|remove|version, warning }
  action: { type: Object, default: null },
  canBackup: { type: Boolean, default: false },
  running: { type: Boolean, default: false },
  restart: { type: String, default: 'now' }
})
const emit = defineEmits(['update:modelValue', 'started'])

const plan = ref(null)
const planning = ref(false)
const starting = ref(false)
const error = ref('')
const changed = ref(false)
const backup = ref(true)
const restartChoice = ref('now')
let planned = null

const items = computed(() => planItems(plan.value))
const skipped = computed(() => (plan.value && plan.value.skipped) || [])
const nothing = computed(() => !!plan.value && plan.value.nothing)
const destructive = computed(() => props.action && props.action.kind === 'remove')
const restartOptions = computed(() => [
  { value: 'now', label: t('software.confirm.RestartNow') },
  { value: 'next', label: t('software.confirm.RestartNext') }
])

watch(() => [props.modelValue, props.action], ([open]) => {
  if (!open || !props.action) return
  plan.value = null
  error.value = ''
  changed.value = false
  backup.value = props.canBackup
  restartChoice.value = props.restart
  load()
}, { immediate: true })

function choices() {
  return { backup: props.canBackup && backup.value, restart: restartChoice.value }
}

function message(e) {
  const key = softwareErrorKey(e)
  return key ? t('software.errors.' + key) : t('software.errors.generic', { message: (e && e.msg) || t('errors.ErrUnknownError') })
}

async function load() {
  planning.value = true
  try {
    const request = withChoices(props.action.request, choices())
    plan.value = await props.server.planSoftware(request)
    planned = request
  } catch (e) {
    error.value = message(e)
  } finally {
    planning.value = false
  }
}

async function confirm() {
  if (!plan.value || plan.value.nothing) return
  starting.value = true
  error.value = ''
  try {
    const request = withChoices(props.action.request, choices())
    let current = plan.value
    // the hash covers the backup and restart choices: plan again when they changed since
    if (JSON.stringify(request) !== JSON.stringify(planned)) {
      current = await props.server.planSoftware(request)
      planned = request
      if (!samePlan(current, plan.value)) {
        plan.value = current
        changed.value = true
        return
      }
      plan.value = current
    }
    const job = await props.server.applySoftware({ ...request, planHash: current.hash })
    emit('started', job, { restart: request.restart })
    emit('update:modelValue', false)
  } catch (e) {
    if (softwareErrorKey(e) === 'changed') {
      changed.value = true
      await load()
    } else {
      error.value = message(e)
    }
  } finally {
    starting.value = false
  }
}

function itemText(i) {
  switch (i.change) {
    case 'install':
      return t('software.confirm.Install', { version: i.to })
    case 'remove':
      return t('software.confirm.RemoveItem', { version: i.from })
    default:
      return i.from ? t('software.confirm.From', { from: i.from, to: i.to }) : i.to
  }
}
</script>

<template>
  <overlay
    :model-value="modelValue"
    closable
    :title="action ? action.title : ''"
    class="software-confirm"
    @update:modelValue="emit('update:modelValue', $event)"
  >
    <p v-if="action && action.warning" class="software-confirm-warning" v-text="action.warning" />

    <div v-if="planning && !plan" class="software-confirm-planning" aria-busy="true">
      <span class="skeleton" style="width: 70%" />
      <span class="skeleton" style="width: 45%" />
      <span class="sr-only" v-text="t('software.confirm.Planning')" />
    </div>

    <template v-else-if="plan">
      <p v-if="changed" class="software-confirm-note" role="status" v-text="t('software.confirm.Changed')" />
      <p v-if="nothing" class="software-confirm-lead" v-text="t('software.confirm.Nothing')" />
      <ul v-else class="software-changes">
        <li v-for="(i, n) in items" :key="n">
          <span class="software-change-name" v-text="i.label" />
          <span class="software-change-what">
            {{ itemText(i) }}<template v-if="i.nextRestart"> · {{ t('software.confirm.NextRestart') }}</template>
          </span>
        </li>
      </ul>
      <template v-if="skipped.length > 0">
        <h3 class="software-confirm-sub" v-text="t('software.confirm.Skipped')" />
        <ul class="software-changes is-skipped">
          <li v-for="(i, n) in skipped" :key="n">
            <span class="software-change-name" v-text="i.name" />
            <span class="software-change-what" v-text="i.reason" />
          </li>
        </ul>
      </template>
      <ul v-if="plan.warnings && plan.warnings.length" class="software-confirm-warnings">
        <li v-for="(w, n) in plan.warnings" :key="n" v-text="w" />
      </ul>

      <div v-if="!nothing" class="software-choices">
        <toggle
          v-model="backup"
          :disabled="!canBackup"
          :label="t('software.confirm.Backup')"
          :hint="canBackup ? t('software.confirm.BackupHint') : t('software.confirm.BackupDenied')"
        />
        <segmented
          v-if="running"
          v-model="restartChoice"
          :label="t('software.confirm.Restart')"
          :options="restartOptions"
          :hint="restartChoice === 'now' ? t('software.confirm.RestartNowHint') : t('software.confirm.RestartNextHint')"
        />
        <p v-else class="software-confirm-hint" v-text="t('software.confirm.StoppedHint')" />
        <p class="software-confirm-hint" v-text="t('software.confirm.Undo')" />
      </div>
    </template>

    <p v-if="error" class="software-confirm-error" role="alert" v-text="error" />

    <div class="form-actions">
      <btn variant="text" @click="emit('update:modelValue', false)" v-text="nothing ? t('software.plugins.Close') : t('software.confirm.Cancel')" />
      <span class="spacer" />
      <btn
        v-if="!nothing"
        :color="destructive ? 'error' : 'primary'"
        :disabled="!plan || planning || starting"
        @click="confirm()"
      >
        <icon v-if="starting || planning" name="loading" spin />{{ action ? action.confirm : '' }}
      </btn>
    </div>
  </overlay>
</template>
