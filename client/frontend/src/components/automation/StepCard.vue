<script setup>
/* eslint-disable vue/no-mutating-props -- steps are the editor's reactive state, edited in place */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import VariableMenu from './VariableMenu.vue'
import { fieldVisible, isDuration, prettyGoDuration, stepFields } from '@/utils/automations'
import { stepSummaryText } from './text'

// One step of the automation in the builder: a collapsed row (drag handle,
// icon, name, one line summary, actions) that opens into its form. The form
// is generated from the step type's JSON schema.
const props = defineProps({
  step: { type: Object, required: true },
  stepType: { type: Object, default: () => null },
  index: { type: Number, required: true },
  count: { type: Number, required: true },
  variables: { type: Array, default: () => [] },
  customVariables: { type: Array, default: () => [] },
  automations: { type: Array, default: () => [] },
  errors: { type: Object, default: () => ({}) }, // { param|field: message }
  dragging: { type: Boolean, default: () => false }
})
const emit = defineEmits(['remove', 'duplicate', 'move', 'dragstart', 'dragend'])

const { t, te } = useI18n()

const TEMPLATED = { command: ['commands'], broadcast: ['message', 'format'], backup: ['name'] }

const fields = computed(() => stepFields(props.stepType).filter(f => fieldVisible(props.step.type, f.key, props.step.params)))
const title = computed(() => props.step.name || (props.stepType ? props.stepType.name : props.step.type))
const summary = computed(() => stepSummaryText(t, te, props.step, props.automations))
const hasError = computed(() => Object.keys(props.errors || {}).length > 0)
const onErrorPolicies = ['abort', 'continue', 'abortRun']

function templated(key) {
  return (TEMPLATED[props.step.type] || []).indexOf(key) !== -1
}

// segmented control only when every option fits as a short word
function useSegmented(field) {
  return field.options.length <= 4 && field.options.every(o => optionLabel(field, o).length <= 10)
}

function optionLabel(field, value) {
  const k = `automations.enum.${field.key}.${value}`
  return te(k) ? t(k) : String(value)
}

function fieldLabel(field) {
  const k = `automations.param.${props.step.type}.${field.key}`
  return te(k) ? t(k) : field.title
}

function fieldError(field) {
  if (props.errors[field.key]) return props.errors[field.key]
  const v = props.step.params[field.key]
  if (field.kind === 'duration' && v && !isDuration(v)) return t('automations.InvalidDuration')
  return ''
}

function setParam(key, value) {
  props.step.params[key] = value
}

function insertVar(key, name, listIndex) {
  const token = `{{${name}}}`
  if (listIndex !== undefined) {
    const list = props.step.params[key]
    list[listIndex] = (list[listIndex] || '') + token
  } else {
    props.step.params[key] = (props.step.params[key] || '') + token
  }
}

function listOf(key) {
  if (!Array.isArray(props.step.params[key])) props.step.params[key] = ['']
  return props.step.params[key]
}

function mapEntries(key) {
  const m = props.step.params[key] || {}
  return Object.keys(m).map(k => [k, m[k]])
}

function setMapEntry(key, oldName, name, value) {
  const m = { ...(props.step.params[key] || {}) }
  if (oldName !== name) delete m[oldName]
  m[name] = value
  props.step.params[key] = m
}

function removeMapEntry(key, name) {
  const m = { ...(props.step.params[key] || {}) }
  delete m[name]
  props.step.params[key] = m
}

function addMapEntry(key) {
  const m = { ...(props.step.params[key] || {}) }
  let i = 1
  while (m['var' + i] !== undefined) i++
  m['var' + i] = ''
  props.step.params[key] = m
}

function onHandleKey(e) {
  if (e.key === 'ArrowUp' && props.index > 0) { e.preventDefault(); emit('move', -1) }
  if (e.key === 'ArrowDown' && props.index < props.count - 1) { e.preventDefault(); emit('move', 1) }
}
</script>

<template>
  <!-- eslint-disable vue/no-mutating-props -->
  <li :class="['step-card', step._open ? 'is-open' : '', hasError ? 'has-error' : '', dragging ? 'is-dragging' : '']" :data-step-type="step.type">
    <div class="step-head">
      <button
        type="button"
        class="step-handle"
        draggable="true"
        :aria-label="t('automations.DragStep', { name: title })"
        :title="t('automations.DragHint')"
        @dragstart="emit('dragstart', $event)"
        @dragend="emit('dragend', $event)"
        @keydown="onHandleKey"
      ><icon name="drag" /></button>
      <button type="button" class="step-toggle" :aria-expanded="!!step._open" @click="step._open = !step._open">
        <icon :name="'step-' + (stepType ? step.type : 'unknown')" class="step-icon" />
        <span class="step-text">
          <span class="step-title truncate" v-text="title" />
          <span v-if="hasError" class="step-sub step-sub-error truncate" v-text="Object.values(errors)[0]" />
          <span v-else class="step-sub truncate" v-text="summary || (stepType ? stepType.description : '')" />
        </span>
        <span v-if="step.onError === 'continue'" class="badge step-flag hide-sm" v-text="t('automations.onError.continueShort')" />
        <span v-else-if="step.onError === 'abortRun'" class="badge step-flag hide-sm" v-text="t('automations.onError.abortRunShort')" />
        <span v-if="step.timeout && isDuration(step.timeout)" class="step-flag-time hide-sm" :title="t('automations.Timeout')" v-text="prettyGoDuration(step.timeout)" />
      </button>
      <div class="step-actions">
        <btn variant="icon" :disabled="index === 0" :aria-label="t('automations.MoveUp')" :tooltip="t('automations.MoveUp')" @click="emit('move', -1)"><icon name="up" /></btn>
        <btn variant="icon" :disabled="index === count - 1" :aria-label="t('automations.MoveDown')" :tooltip="t('automations.MoveDown')" @click="emit('move', 1)"><icon name="down" /></btn>
        <btn variant="icon" class="hide-sm" :aria-label="t('automations.Duplicate')" :tooltip="t('automations.Duplicate')" @click="emit('duplicate')"><icon name="duplicate" /></btn>
        <btn variant="icon" class="danger" :aria-label="t('automations.RemoveStep')" :tooltip="t('automations.RemoveStep')" @click="emit('remove')"><icon name="remove" /></btn>
      </div>
    </div>

    <div v-if="step._open" class="step-body">
      <p v-if="!stepType" class="form-error"><icon name="offline-alert" />{{ t('automations.UnknownStepType', { type: step.type }) }}</p>
      <div class="step-fields">
        <template v-for="field in fields" :key="field.key">
          <!-- list of strings, e.g. console commands -->
          <div v-if="field.kind === 'list'" class="mini-field span-2">
            <span class="mini-label">{{ fieldLabel(field) }}<span v-if="field.required" class="req" aria-hidden="true">*</span></span>
            <div v-for="(_, li) in listOf(field.key)" :key="li" class="list-row">
              <div class="input-with-menu">
                <input v-model="step.params[field.key][li]" class="mini-input mono-input" type="text" :aria-label="fieldLabel(field) + ' ' + (li + 1)" :maxlength="1000" />
                <variable-menu v-if="templated(field.key)" :variables="variables" :custom="customVariables" @insert="insertVar(field.key, $event, li)" />
              </div>
              <btn variant="icon" :disabled="listOf(field.key).length <= 1" :aria-label="t('automations.RemoveLine')" @click="step.params[field.key].splice(li, 1)"><icon name="close" /></btn>
            </div>
            <button type="button" class="link-button" @click="listOf(field.key).push('')"><icon name="plus" />{{ t('automations.AddLine') }}</button>
            <span v-if="fieldError(field)" class="mini-error" v-text="fieldError(field)" />
          </div>

          <!-- extra variables -->
          <div v-else-if="field.kind === 'map'" class="mini-field span-2">
            <span class="mini-label" v-text="fieldLabel(field)" />
            <div v-for="[name, value] in mapEntries(field.key)" :key="name" class="map-row">
              <input :value="name" class="mini-input" type="text" :aria-label="t('automations.VariableName')" @change="setMapEntry(field.key, name, $event.target.value, value)" />
              <input :value="value" class="mini-input" type="text" :aria-label="t('automations.VariableValue')" @input="setMapEntry(field.key, name, name, $event.target.value)" />
              <btn variant="icon" :aria-label="t('automations.RemoveLine')" @click="removeMapEntry(field.key, name)"><icon name="close" /></btn>
            </div>
            <button type="button" class="link-button" @click="addMapEntry(field.key)"><icon name="plus" />{{ t('automations.AddVariable') }}</button>
          </div>

          <!-- enums: segmented when short, select otherwise -->
          <div v-else-if="field.kind === 'select'" class="mini-field">
            <span :id="step._key + field.key" class="mini-label" v-text="fieldLabel(field)" />
            <div v-if="useSegmented(field)" class="segmented segmented-fill" role="radiogroup" :aria-labelledby="step._key + field.key">
              <button
                v-for="o in field.options"
                :key="o"
                type="button"
                role="radio"
                :aria-checked="step.params[field.key] === o"
                :class="['segment', (step.params[field.key] ?? field.default) === o ? 'active' : '']"
                @click="setParam(field.key, o)"
                v-text="optionLabel(field, o)"
              />
            </div>
            <label v-else class="select-input">
              <select :value="step.params[field.key] ?? field.default" :aria-labelledby="step._key + field.key" @change="setParam(field.key, $event.target.value)">
                <option v-for="o in field.options" :key="o" :value="o" v-text="optionLabel(field, o)" />
              </select>
            </label>
          </div>

          <!-- another automation -->
          <label v-else-if="field.kind === 'automation'" class="mini-field">
            <span class="mini-label">{{ fieldLabel(field) }}<span class="req" aria-hidden="true">*</span></span>
            <span class="select-input">
              <select :value="step.params[field.key]" @change="setParam(field.key, Number($event.target.value))">
                <option :value="null" disabled v-text="t('automations.PickAutomation')" />
                <option v-for="a in automations" :key="a.id" :value="a.id" v-text="a.name" />
              </select>
            </span>
            <span v-if="fieldError(field)" class="mini-error" v-text="fieldError(field)" />
          </label>

          <label v-else-if="field.kind === 'number'" class="mini-field">
            <span class="mini-label" v-text="fieldLabel(field)" />
            <input :value="step.params[field.key] ?? field.default" class="mini-input num-input" type="number" :min="field.min" :max="field.max" @input="setParam(field.key, $event.target.value === '' ? null : Number($event.target.value))" />
            <span v-if="fieldError(field)" class="mini-error" v-text="fieldError(field)" />
          </label>

          <!-- text and durations -->
          <div v-else :class="['mini-field', field.kind === 'duration' ? '' : 'span-2']">
            <label :for="step._key + field.key" class="mini-label">{{ fieldLabel(field) }}<span v-if="field.required" class="req" aria-hidden="true">*</span></label>
            <div class="input-with-menu">
              <input
                :id="step._key + field.key"
                :value="step.params[field.key]"
                :class="['mini-input', fieldError(field) ? 'is-invalid' : '']"
                type="text"
                :placeholder="field.kind === 'duration' ? (field.default || t('automations.DurationPlaceholder')) : (field.default || '')"
                :maxlength="field.maxLength"
                @input="setParam(field.key, $event.target.value)"
              />
              <variable-menu v-if="templated(field.key)" :variables="variables" :custom="customVariables" @insert="insertVar(field.key, $event)" />
            </div>
            <span v-if="fieldError(field)" class="mini-error" v-text="fieldError(field)" />
            <span v-else-if="field.description && field.kind !== 'duration'" class="mini-hint" v-text="field.description" />
          </div>
        </template>
      </div>

      <details class="step-advanced" :open="!!(step.timeout || (step.onError && step.onError !== 'abort') || errors.timeout || errors.name)">
        <summary v-text="t('automations.StepSettings')" />
        <div class="step-fields">
          <label class="mini-field">
            <span class="mini-label" v-text="t('automations.StepName')" />
            <input v-model="step.name" class="mini-input" type="text" maxlength="100" :placeholder="stepType ? stepType.name : ''" />
          </label>
          <label class="mini-field">
            <span class="mini-label" v-text="t('automations.Timeout')" />
            <input v-model="step.timeout" :class="['mini-input', step.timeout && !isDuration(step.timeout) ? 'is-invalid' : '']" type="text" :placeholder="stepType && stepType.defaultTimeout ? prettyGoDuration(stepType.defaultTimeout) : t('automations.NoTimeout')" />
            <span v-if="errors.timeout || (step.timeout && !isDuration(step.timeout))" class="mini-error" v-text="errors.timeout || t('automations.InvalidDuration')" />
          </label>
          <div class="mini-field span-2">
            <span :id="step._key + 'onError'" class="mini-label" v-text="t('automations.OnError')" />
            <div class="segmented segmented-fill" role="radiogroup" :aria-labelledby="step._key + 'onError'">
              <button
                v-for="p in onErrorPolicies"
                :key="p"
                type="button"
                role="radio"
                :aria-checked="(step.onError || 'abort') === p"
                :class="['segment', (step.onError || 'abort') === p ? 'active' : '']"
                @click="step.onError = p"
                v-text="t('automations.onError.' + p)"
              />
            </div>
            <span class="mini-hint" v-text="t('automations.onError.' + (step.onError || 'abort') + 'Hint')" />
          </div>
        </div>
      </details>
      <p v-if="stepType && stepType.scopes && stepType.scopes.length" class="step-scopes">
        {{ t('automations.NeedsScopes') }} <span v-for="s in stepType.scopes" :key="s" class="scope-name" v-text="s" />
      </p>
    </div>
  </li>
</template>
