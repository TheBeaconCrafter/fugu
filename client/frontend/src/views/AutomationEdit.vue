<script setup>
import { ref, computed, inject, onMounted, onBeforeUnmount, watch, nextTick } from 'vue'
import { useRoute, useRouter, onBeforeRouteLeave } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import StepCard from '@/components/automation/StepCard.vue'
import TriggerEditor from '@/components/automation/TriggerEditor.vue'
import TargetPicker from '@/components/automation/TargetPicker.vue'
import { loadAllServers, loadNodes, loadSchema } from '@/components/automation/lookups'
import {
  apiError, findStepType, groupStepTypes, isDuration, isTargetEmpty, moveItem, newStep, newStepKey,
  parseErrorField, toEditorState, toInput
} from '@/utils/automations'
import { parseCron } from '@/utils/cron'

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')
const pageTitle = inject('pageTitle', null)
const route = useRoute()
const router = useRouter()

const isNew = computed(() => !route.params.id)
const schema = ref(null)
const state = ref(null)
const servers = ref(null)
const nodes = ref([])
const automations = ref([])
const saving = ref(false)
const loadError = ref(false)
const errors = ref({})
const savedSnapshot = ref('')
const drag = ref(null) // { kind: 'step', from } | { kind: 'new', type }
const dropIndex = ref(-1)
const stepList = ref(null)

const groups = computed(() => groupStepTypes((schema.value && schema.value.stepTypes) || []))
const maxSteps = computed(() => (schema.value && schema.value.limits && schema.value.limits.maxSteps) || 50)
const customVariables = computed(() => Object.keys((state.value && state.value.variables) || {}).filter(Boolean))
const otherAutomations = computed(() => automations.value.filter(a => String(a.id) !== String(route.params.id)))
const dirty = computed(() => state.value && schema.value && JSON.stringify(toInput(state.value, schema.value)) !== savedSnapshot.value)
const variableRows = ref([])

onMounted(async () => {
  try {
    schema.value = await loadSchema(api)
    let source = null
    if (!isNew.value) {
      source = await api.automation.get(route.params.id)
      if (pageTitle) pageTitle.value = source.name
    } else if (route.query.template) {
      if (pageTitle) pageTitle.value = t('automations.New')
      const templates = (await api.automation.getTemplates()) || []
      const tpl = templates.find(x => x.key === route.query.template)
      if (tpl) source = { ...tpl.automation, enabled: tpl.automation.enabled }
    }
    if (isNew.value && !route.query.template && pageTitle) pageTitle.value = t('automations.New')
    state.value = toEditorState(source)
    if (!source) state.value.steps = []
    variableRows.value = Object.keys(state.value.variables).map(k => ({ key: k, value: state.value.variables[k] }))
    savedSnapshot.value = isNew.value ? '' : JSON.stringify(toInput(state.value, schema.value))
  } catch {
    loadError.value = true
    return
  }
  loadAllServers(api).then(s => { servers.value = s }).catch(() => { servers.value = [] })
  loadNodes(api).then(n => { nodes.value = n })
  api.automation.list().then(a => { automations.value = a || [] }).catch(() => {})
  window.addEventListener('beforeunload', onBeforeUnload)
})

onBeforeUnmount(() => window.removeEventListener('beforeunload', onBeforeUnload))

function onBeforeUnload(e) {
  if (dirty.value && !saving.value) {
    e.preventDefault()
    e.returnValue = ''
  }
}

let leaveConfirmed = false
onBeforeRouteLeave((to) => {
  if (leaveConfirmed || !dirty.value) return true
  events.emit(
    'confirm',
    t('common.ConfirmLeave'),
    { text: t('common.Discard'), icon: 'remove', color: 'error', action: () => { leaveConfirmed = true; router.push(to) } },
    { color: 'neutral' }
  )
  return false
})

watch(variableRows, rows => {
  if (!state.value) return
  const out = {}
  for (const r of rows) if (r.key.trim()) out[r.key.trim()] = r.value
  state.value.variables = out
}, { deep: true })

// --- steps ---------------------------------------------------------------

function addStep(type, at = -1) {
  if (state.value.steps.length >= maxSteps.value) return
  const st = findStepType(schema.value, type)
  if (!st) return
  const step = newStep(st)
  state.value.steps.forEach(s => { s._open = false })
  if (at < 0 || at > state.value.steps.length) state.value.steps.push(step)
  else state.value.steps.splice(at, 0, step)
  shiftErrors()
  nextTick(() => {
    const el = stepList.value && stepList.value.querySelector(`[data-key="${step._key}"]`)
    if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
  })
}

function removeStep(i) {
  state.value.steps.splice(i, 1)
  shiftErrors()
}

function duplicateStep(i) {
  const src = state.value.steps[i]
  const copy = JSON.parse(JSON.stringify(src))
  copy._key = newStepKey()
  copy.id = ''
  copy._open = true
  src._open = false
  state.value.steps.splice(i + 1, 0, copy)
  shiftErrors()
}

function moveStep(i, delta) {
  state.value.steps = moveItem(state.value.steps, i, i + delta)
  shiftErrors()
  nextTick(() => {
    const handles = stepList.value ? stepList.value.querySelectorAll('.step-handle') : []
    const el = handles[i + delta]
    if (el) el.focus()
  })
}

// server errors point at step indexes; drop them once the list changes
function shiftErrors() {
  if (errors.value.steps) errors.value = { ...errors.value, steps: {} }
}

function onStepDragStart(i, e) {
  drag.value = { kind: 'step', from: i }
  e.dataTransfer.effectAllowed = 'move'
  e.dataTransfer.setData('text/plain', state.value.steps[i].type)
  const card = e.target.closest('.step-card')
  if (card && e.dataTransfer.setDragImage) e.dataTransfer.setDragImage(card, 24, 24)
}

function onPaletteDragStart(type, e) {
  drag.value = { kind: 'new', type }
  e.dataTransfer.effectAllowed = 'copy'
  e.dataTransfer.setData('text/plain', type)
}

function onDragEnd() {
  drag.value = null
  dropIndex.value = -1
}

function onListDragOver(e) {
  if (!drag.value) return
  e.preventDefault()
  const cards = [...(stepList.value ? stepList.value.querySelectorAll('.step-card') : [])]
  let idx = cards.length
  for (let i = 0; i < cards.length; i++) {
    const r = cards[i].getBoundingClientRect()
    if (e.clientY < r.top + r.height / 2) { idx = i; break }
  }
  dropIndex.value = idx
  e.dataTransfer.dropEffect = drag.value.kind === 'new' ? 'copy' : 'move'
}

function onListDrop(e) {
  if (!drag.value) return
  e.preventDefault()
  const at = dropIndex.value < 0 ? state.value.steps.length : dropIndex.value
  if (drag.value.kind === 'new') {
    addStep(drag.value.type, at)
  } else {
    const from = drag.value.from
    const to = at > from ? at - 1 : at
    if (to !== from) {
      state.value.steps = moveItem(state.value.steps, from, to)
      shiftErrors()
    }
  }
  onDragEnd()
}

function onListDragLeave(e) {
  if (stepList.value && !stepList.value.contains(e.relatedTarget)) dropIndex.value = -1
}

// --- validation and save -------------------------------------------------

function clientErrors() {
  const e = { steps: {}, triggers: {} }
  if (!state.value.name.trim()) e.name = t('automations.errors.nameRequired')
  if (state.value.steps.length === 0) e.stepsGeneral = t('automations.errors.noSteps')
  state.value.triggers.forEach((tr, i) => {
    if (tr.type === 'cron' && !parseCron(tr.cron).valid) e.triggers[i] = t('automations.errors.badCron')
  })
  state.value.steps.forEach((s, i) => {
    const st = findStepType(schema.value, s.type)
    const se = {}
    if (s.timeout && !isDuration(s.timeout)) se.timeout = t('automations.InvalidDuration')
    if (st) {
      const props = st.schema.properties || {}
      for (const key of st.schema.required || []) {
        const v = s.params[key]
        const empty = v === undefined || v === null || v === '' || (Array.isArray(v) && v.filter(x => String(x).trim()).length === 0)
        if (empty) se[key] = t('automations.errors.required')
      }
      for (const key of Object.keys(props)) {
        if (props[key].format === 'duration' && s.params[key] && !isDuration(s.params[key])) se[key] = t('automations.InvalidDuration')
      }
    }
    if (Object.keys(se).length) e.steps[i] = se
  })
  const has = e.name || e.stepsGeneral || Object.keys(e.steps).length || Object.keys(e.triggers).length
  return has ? e : null
}

function openErrorSteps(e) {
  for (const i of Object.keys(e.steps || {})) {
    if (state.value.steps[i]) state.value.steps[i]._open = true
  }
}

async function save() {
  const ce = clientErrors()
  if (ce) {
    errors.value = ce
    openErrorSteps(ce)
    toast.error(t('automations.errors.fixFirst'))
    return
  }
  errors.value = {}
  saving.value = true
  try {
    const input = toInput(state.value, schema.value)
    const saved = isNew.value ? await api.automation.create(input) : await api.automation.update(route.params.id, input)
    savedSnapshot.value = JSON.stringify(input)
    toast.success(t(isNew.value ? 'automations.Created' : 'automations.Saved'))
    leaveConfirmed = true
    router.push({ name: 'AutomationView', params: { id: saved.id } })
  } catch (err) {
    const ae = apiError(err)
    const msg = ae.reason || ae.msg || t('errors.' + (ae.code || 'ErrUnknownError'))
    const f = parseErrorField(ae.field)
    const e = { steps: {}, triggers: {} }
    if (ae.code === 'ErrAutomationTargetPermission') {
      e.targets = t('errors.ErrAutomationTargetPermission', { scope: ae.scope, server: serverName(ae.server) })
    } else if (f && f.section === 'steps' && f.index !== undefined) {
      e.steps[f.index] = { [f.param || f.field || 'general']: msg }
    } else if (f && f.section === 'triggers' && f.index !== undefined) {
      e.triggers[f.index] = msg
    } else if (f && f.section === 'targets') {
      e.targets = msg
    } else if (f && (f.section === 'name' || f.section === 'description')) {
      e[f.section] = msg
    } else if (ae.code) {
      e.general = t('errors.' + ae.code, ae)
    }
    errors.value = e
    openErrorSteps(e)
  } finally {
    saving.value = false
  }
}

function serverName(id) {
  const s = (servers.value || []).find(x => x.id === id)
  return s ? s.name : id
}

function deleteAutomation() {
  events.emit(
    'confirm',
    { title: t('automations.DeleteTitle', { name: state.value.name }), body: t('automations.DeleteBody') },
    {
      text: t('automations.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.automation.delete(route.params.id)
        toast.success(t('automations.Deleted'))
        leaveConfirmed = true
        router.push({ name: 'AutomationList' })
      }
    },
    { color: 'neutral' }
  )
}

function cancel() {
  if (isNew.value) router.push({ name: 'AutomationList' })
  else router.push({ name: 'AutomationView', params: { id: route.params.id } })
}

function stepErrors(i) {
  return (errors.value.steps && errors.value.steps[i]) || {}
}
</script>

<template>
  <div class="page automation-edit-page">
    <router-link v-if="isNew" class="page-back" :to="{ name: 'AutomationList' }"><icon name="back" />{{ t('automations.Automations') }}</router-link>
    <router-link v-else class="page-back" :to="{ name: 'AutomationView', params: { id: route.params.id } }"><icon name="back" />{{ state ? state.name || t('automations.Automation') : t('automations.Automation') }}</router-link>

    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="isNew ? t('automations.New') : t('automations.EditTitle')" />
        <p class="page-description" v-text="t('automations.EditDescription')" />
      </div>
      <div v-if="state" class="page-actions">
        <btn variant="text" @click="cancel()" v-text="t('common.Cancel')" />
        <btn color="primary" :disabled="saving" @click="save()"><icon :name="saving ? 'loading' : 'save'" :spin="saving" />{{ t('common.Save') }}</btn>
      </div>
    </div>

    <div v-if="loadError" class="card inline-empty">
      <icon name="offline-alert" />
      <span v-text="t('automations.LoadFailed')" />
    </div>

    <div v-else-if="!state" class="automation-editor" aria-busy="true">
      <div class="editor-main"><div class="card"><span class="skeleton" style="height: 12rem" /></div></div>
      <div class="editor-side"><div class="card"><span class="skeleton" style="height: 8rem" /></div></div>
    </div>

    <form v-else class="automation-editor" novalidate @submit.prevent="save()">
      <p v-if="errors.general" class="run-error editor-error" role="alert"><icon name="offline-alert" /><span v-text="errors.general" /></p>
      <div class="editor-main">
        <section class="card editor-general">
          <div class="general-grid">
            <label class="mini-field">
              <span class="mini-label">{{ t('common.Name') }}<span class="req" aria-hidden="true">*</span></span>
              <input v-model="state.name" :class="['mini-input', errors.name ? 'is-invalid' : '']" type="text" maxlength="100" :placeholder="t('automations.NamePlaceholder')" required />
              <span v-if="errors.name" class="mini-error" v-text="errors.name" />
            </label>
            <label class="mini-field">
              <span class="mini-label" v-text="t('common.Description')" />
              <input v-model="state.description" class="mini-input" type="text" maxlength="1000" :placeholder="t('automations.DescriptionPlaceholder')" />
              <span v-if="errors.description" class="mini-error" v-text="errors.description" />
            </label>
          </div>
          <label class="switch-wrapper editor-enabled">
            <input v-model="state.enabled" type="checkbox" />
            <span class="switch" />
            <div class="label" v-text="t('automations.EnabledToggle')" />
            <div class="hint" v-text="t('automations.EnabledHint')" />
          </label>
        </section>

        <section class="card editor-steps">
          <div class="card-header">
            <h2 class="card-title" v-text="t('automations.Steps')" />
            <span class="card-count" v-text="t('automations.StepLimit', { n: state.steps.length, max: maxSteps })" />
          </div>
          <p v-if="errors.stepsGeneral" class="mini-error" v-text="errors.stepsGeneral" />
          <ol
            ref="stepList"
            :class="['step-list', drag ? 'is-drag-active' : '', state.steps.length === 0 ? 'is-empty' : '']"
            @dragover="onListDragOver"
            @drop="onListDrop"
            @dragleave="onListDragLeave"
          >
            <template v-for="(step, i) in state.steps" :key="step._key">
              <li v-if="drag && dropIndex === i" class="drop-marker" aria-hidden="true" />
              <step-card
                :data-key="step._key"
                :step="step"
                :step-type="findStepType(schema, step.type)"
                :index="i"
                :count="state.steps.length"
                :variables="schema.variables || []"
                :custom-variables="customVariables"
                :automations="otherAutomations"
                :errors="stepErrors(i)"
                :dragging="!!drag && drag.kind === 'step' && drag.from === i"
                @remove="removeStep(i)"
                @duplicate="duplicateStep(i)"
                @move="moveStep(i, $event)"
                @dragstart="onStepDragStart(i, $event)"
                @dragend="onDragEnd"
              />
            </template>
            <li v-if="drag && dropIndex === state.steps.length && state.steps.length" class="drop-marker" aria-hidden="true" />
            <li v-if="state.steps.length === 0" class="step-empty">
              <icon name="automation" />
              <span v-text="t('automations.NoStepsYet')" />
            </li>
          </ol>

          <div class="step-palette" :aria-label="t('automations.AddStep')">
            <h3 class="palette-title" v-text="t('automations.AddStep')" />
            <div class="palette-groups">
              <div v-for="g in groups" :key="g.category" class="palette-group">
                <span class="palette-group-title" v-text="t('automations.category.' + g.category)" />
                <div class="palette-items">
                  <button
                    v-for="st in g.types"
                    :key="st.type"
                    type="button"
                    class="palette-item"
                    draggable="true"
                    :title="st.description"
                    :disabled="state.steps.length >= maxSteps"
                    @click="addStep(st.type)"
                    @dragstart="onPaletteDragStart(st.type, $event)"
                    @dragend="onDragEnd"
                  >
                    <icon :name="'step-' + st.type" />
                    <span class="truncate" v-text="st.name" />
                  </button>
                </div>
              </div>
            </div>
          </div>
        </section>
      </div>

      <div class="editor-side">
        <section class="card">
          <div class="card-header"><h2 class="card-title" v-text="t('automations.Triggers')" /></div>
          <trigger-editor :triggers="state.triggers" :events="schema.events || []" :max="(schema.limits && schema.limits.maxTriggers) || 20" :errors="errors.triggers || {}" />
        </section>

        <section class="card">
          <div class="card-header"><h2 class="card-title" v-text="t('automations.Targets')" /></div>
          <target-picker :targets="state.targets" :servers="servers" :nodes="nodes" :error="errors.targets || ''" />
          <p v-if="isTargetEmpty(state.targets) && !errors.targets" class="inline-note target-empty-note"><icon name="offline-alert" />{{ t('automations.targets.emptyWarning') }}</p>
        </section>

        <section class="card">
          <div class="card-header"><h2 class="card-title" v-text="t('automations.RunOptions')" /></div>
          <div class="mini-field">
            <span id="target-mode-label" class="mini-label" v-text="t('automations.TargetMode')" />
            <div class="segmented segmented-fill" role="radiogroup" aria-labelledby="target-mode-label">
              <button v-for="m in ['sequential', 'parallel']" :key="m" type="button" role="radio" :aria-checked="state.options.targetMode === m" :class="['segment', state.options.targetMode === m ? 'active' : '']" @click="state.options.targetMode = m" v-text="t('automations.mode.' + m)" />
            </div>
            <span class="mini-hint" v-text="t('automations.mode.' + state.options.targetMode + 'Hint')" />
          </div>
          <label v-if="state.options.targetMode === 'parallel'" class="mini-field">
            <span class="mini-label" v-text="t('automations.MaxParallel')" />
            <input v-model.number="state.options.maxParallel" class="mini-input num-input" type="number" min="0" max="100" />
            <span class="mini-hint" v-text="t('automations.MaxParallelHint')" />
          </label>
          <label class="switch-wrapper">
            <input v-model="state.options.allowOverlap" type="checkbox" />
            <span class="switch" />
            <div class="label" v-text="t('automations.AllowOverlap')" />
            <div class="hint" v-text="t('automations.AllowOverlapHint')" />
          </label>

          <div class="mini-field">
            <span class="mini-label" v-text="t('automations.Variables')" />
            <div v-for="(row, i) in variableRows" :key="i" class="map-row">
              <input v-model="row.key" class="mini-input" type="text" :aria-label="t('automations.VariableName')" :placeholder="t('automations.VariableName')" />
              <input v-model="row.value" class="mini-input" type="text" :aria-label="t('automations.VariableValue')" :placeholder="t('automations.VariableValue')" />
              <btn variant="icon" :aria-label="t('automations.RemoveLine')" @click="variableRows.splice(i, 1)"><icon name="close" /></btn>
            </div>
            <button type="button" class="link-button" @click="variableRows.push({ key: '', value: '' })"><icon name="plus" />{{ t('automations.AddVariable') }}</button>
            <span class="mini-hint" v-text="t('automations.VariablesHint')" />
          </div>
        </section>

        <section v-if="!isNew" class="card danger-zone">
          <div class="danger-row">
            <div>
              <h2 class="card-title" v-text="t('automations.Delete')" />
              <p class="mini-hint" v-text="t('automations.DeleteHint')" />
            </div>
            <btn color="error" @click="deleteAutomation()"><icon name="remove" />{{ t('automations.Delete') }}</btn>
          </div>
        </section>
      </div>
    </form>
  </div>
</template>
