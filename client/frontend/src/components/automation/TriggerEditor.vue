<script setup>
/* eslint-disable vue/no-mutating-props -- the trigger list is the editor's reactive state, edited in place */
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { CRON_PRESETS, nextCronRuns, parseCron } from '@/utils/cron'
import { newStepKey } from '@/utils/automations'
import { cronText, eventText } from './text'
import { formatDateTime } from '@/utils/format'

// Triggers of an automation: cron schedules (with presets, a readable
// description and the next fire times) and panel/server events.
const props = defineProps({
  triggers: { type: Array, required: true },
  events: { type: Array, default: () => [] }, // [{ name, description }]
  max: { type: Number, default: () => 20 },
  errors: { type: Object, default: () => ({}) } // { index: message }
})

const { t, te, locale } = useI18n()

const browserZone = (() => {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone } catch { return '' }
})()
const zones = computed(() => {
  try { return Intl.supportedValuesOf('timeZone') } catch { return [] }
})

function add(type) {
  if (type === 'event') props.triggers.push({ _key: newStepKey(), type: 'event', event: (props.events[0] || {}).name || '', cron: '', timezone: '' })
  else props.triggers.push({ _key: newStepKey(), type: 'cron', cron: '0 4 * * *', timezone: '', event: '' })
}

function setType(tr, type) {
  tr.type = type
  if (type === 'event' && !tr.event) tr.event = (props.events[0] || {}).name || ''
  if (type === 'cron' && !tr.cron) tr.cron = '0 4 * * *'
}

function cronError(tr) {
  const p = parseCron(tr.cron)
  if (p.valid) return ''
  return t('automations.cron.error.' + p.error)
}

function nextRuns(tr) {
  // fire times are computed in the browser's zone; skip when another zone is set
  if (tr.timezone && tr.timezone !== browserZone) return []
  return nextCronRuns(tr.cron, new Date(), 3)
}

function presetValue(tr) {
  const p = CRON_PRESETS.find(x => x.cron === tr.cron.trim())
  return p ? p.key : ''
}

function applyPreset(tr, key) {
  const p = CRON_PRESETS.find(x => x.key === key)
  if (p) tr.cron = p.cron
}

function eventDescription(name) {
  const e = props.events.find(x => x.name === name)
  return e ? e.description : ''
}
</script>

<template>
  <!-- eslint-disable vue/no-mutating-props -->
  <div class="trigger-editor">
    <p v-if="triggers.length === 0" class="inline-note" v-text="t('automations.trigger.noneHint')" />
    <div v-for="(tr, i) in triggers" :key="tr._key" :class="['trigger-row', errors[i] ? 'has-error' : '']">
      <div class="trigger-top">
        <div class="segmented" role="radiogroup" :aria-label="t('automations.TriggerType')">
          <button type="button" role="radio" :aria-checked="tr.type === 'cron'" :class="['segment', tr.type === 'cron' ? 'active' : '']" @click="setType(tr, 'cron')"><icon name="trigger-cron" />{{ t('automations.trigger.cron') }}</button>
          <button type="button" role="radio" :aria-checked="tr.type === 'event'" :class="['segment', tr.type === 'event' ? 'active' : '']" @click="setType(tr, 'event')"><icon name="trigger-event" />{{ t('automations.trigger.event') }}</button>
        </div>
        <span class="spacer" />
        <btn variant="icon" class="danger" :aria-label="t('automations.RemoveTrigger')" :tooltip="t('automations.RemoveTrigger')" @click="triggers.splice(i, 1)"><icon name="remove" /></btn>
      </div>

      <template v-if="tr.type === 'cron'">
        <div class="trigger-fields">
          <label class="mini-field">
            <span class="mini-label" v-text="t('automations.cron.Preset')" />
            <span class="select-input">
              <select :value="presetValue(tr)" @change="applyPreset(tr, $event.target.value)">
                <option value="" v-text="t('automations.cron.presets.custom')" />
                <option v-for="p in CRON_PRESETS" :key="p.key" :value="p.key" v-text="t('automations.cron.presets.' + p.key)" />
              </select>
            </span>
          </label>
          <label class="mini-field">
            <span class="mini-label" v-text="t('automations.cron.Expression')" />
            <input v-model="tr.cron" :class="['mini-input', 'mono-input', cronError(tr) ? 'is-invalid' : '']" type="text" spellcheck="false" autocomplete="off" placeholder="0 4 * * *" />
          </label>
        </div>
        <p v-if="cronError(tr) || errors[i]" class="mini-error" v-text="errors[i] || cronError(tr)" />
        <div v-else class="cron-readout">
          <span v-if="!presetValue(tr)" class="cron-text" v-text="cronText(t, tr.cron)" />
          <span v-if="nextRuns(tr).length" class="cron-next truncate">{{ t('automations.cron.Next') }} {{ nextRuns(tr).map(d => formatDateTime(d, locale)).join(', ') }}</span>
        </div>
        <label class="mini-field">
          <span class="mini-label" v-text="t('automations.cron.Timezone')" />
          <input v-model="tr.timezone" class="mini-input" type="text" list="fugu-timezones" :placeholder="t('automations.cron.TimezonePlaceholder')" autocomplete="off" />
        </label>
      </template>

      <template v-else>
        <label class="mini-field">
          <span class="mini-label" v-text="t('automations.trigger.Event')" />
          <span class="select-input">
            <select v-model="tr.event">
              <option v-for="e in events" :key="e.name" :value="e.name" v-text="eventText(t, te, e.name)" />
            </select>
          </span>
        </label>
        <p v-if="errors[i]" class="mini-error" v-text="errors[i]" />
        <p v-else class="mini-hint" v-text="eventDescription(tr.event)" />
      </template>
    </div>

    <div v-if="triggers.length < max" class="trigger-add">
      <button type="button" class="link-button" @click="add('cron')"><icon name="plus" />{{ t('automations.AddSchedule') }}</button>
      <button type="button" class="link-button" @click="add('event')"><icon name="plus" />{{ t('automations.AddEvent') }}</button>
    </div>
    <datalist id="fugu-timezones">
      <option v-for="z in zones" :key="z" :value="z" />
    </datalist>
  </div>
</template>
