<script setup>
/* eslint-disable vue/no-mutating-props -- the policy is the parent form's reactive state, edited in place */
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { scheduleError, scheduleForm, scheduleFromForm, retentionParts } from '@/utils/backups'
import { nextCronRuns, parseCron } from '@/utils/cron'
import { formatDateTime } from '@/utils/format'

// Schedule and retention of a backup policy (server or panel):
// presets (hourly, every 6 h, daily, weekly), an interval or a custom cron,
// time zone, keep-last and max-age.
const props = defineProps({
  policy: { type: Object, required: true },
  disabled: { type: Boolean, default: () => false }
})

const { t, locale } = useI18n()
const form = ref(scheduleForm(props.policy))
const DAYS = [1, 2, 3, 4, 5, 6, 0]

watch(() => [props.policy.schedule, props.policy.intervalMinutes], () => {
  const current = scheduleFromForm(form.value)
  if (current.schedule !== (props.policy.schedule || '') || current.intervalMinutes !== (props.policy.intervalMinutes || 0)) {
    form.value = scheduleForm(props.policy)
  }
})

watch(form, f => {
  if (scheduleError(f)) return
  const s = scheduleFromForm(f)
  props.policy.schedule = s.schedule
  props.policy.intervalMinutes = s.intervalMinutes
}, { deep: true })

const error = computed(() => scheduleError(form.value))
const zones = computed(() => {
  try { return Intl.supportedValuesOf('timeZone') } catch { return [] }
})
const browserZone = (() => {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone } catch { return '' }
})()
const preview = computed(() => {
  const s = scheduleFromForm(form.value).schedule
  if (!s || error.value || (props.policy.timezone && props.policy.timezone !== browserZone)) return []
  if (!parseCron(s).valid) return []
  return nextCronRuns(s, new Date(), 2)
})
const usesCron = computed(() => ['hourly', 'daily', 'weekly', 'custom'].indexOf(form.value.mode) !== -1)
const retention = computed(() => retentionParts(props.policy).map(p => t('backups.retention.' + p.key, { n: p.n }, p.n || 1)).join(' · '))

function dayName(d) {
  // 2026-12-13 is a Sunday
  const date = new Date(2026, 11, 13 + d)
  try { return new Intl.DateTimeFormat(locale.value.replace('_', '-'), { weekday: 'long' }).format(date) } catch { return String(d) }
}
</script>

<template>
  <!-- eslint-disable vue/no-mutating-props -->
  <div class="schedule-fields">
    <div class="field-grid">
      <label class="mini-field">
        <span class="mini-label" v-text="t('backups.schedule.Repeat')" />
        <span class="select-input">
          <select v-model="form.mode" :disabled="disabled">
            <option v-for="m in ['hourly', 'every6h', 'daily', 'weekly', 'interval', 'custom']" :key="m" :value="m" v-text="t('backups.schedule.modes.' + m)" />
          </select>
        </span>
      </label>
      <label v-if="form.mode === 'weekly'" class="mini-field">
        <span class="mini-label" v-text="t('backups.schedule.Day')" />
        <span class="select-input">
          <select v-model.number="form.day" :disabled="disabled">
            <option v-for="d in DAYS" :key="d" :value="d" v-text="dayName(d)" />
          </select>
        </span>
      </label>
      <label v-if="form.mode === 'daily' || form.mode === 'weekly'" class="mini-field">
        <span class="mini-label" v-text="t('backups.schedule.Time')" />
        <input v-model="form.time" class="mini-input time-input" type="time" :disabled="disabled" />
      </label>
      <label v-if="form.mode === 'interval'" class="mini-field">
        <span class="mini-label" v-text="t('backups.schedule.EveryMinutes')" />
        <input v-model.number="form.intervalMinutes" class="mini-input num-input" type="number" min="5" max="525600" :disabled="disabled" />
      </label>
      <label v-if="form.mode === 'custom'" class="mini-field span-2">
        <span class="mini-label" v-text="t('backups.schedule.Cron')" />
        <input v-model="form.cron" :class="['mini-input', 'mono-input', error ? 'is-invalid' : '']" type="text" spellcheck="false" placeholder="0 4 * * *" :disabled="disabled" />
      </label>
      <label v-if="usesCron" class="mini-field">
        <span class="mini-label" v-text="t('backups.schedule.Timezone')" />
        <input v-model="policy.timezone" class="mini-input" type="text" list="fugu-backup-zones" :placeholder="t('backups.schedule.TimezonePlaceholder')" :disabled="disabled" autocomplete="off" />
      </label>
    </div>
    <p v-if="error" class="mini-error" v-text="t('backups.errors.' + error)" />
    <p v-else-if="preview.length" class="mini-hint tabular">{{ t('backups.schedule.Next') }} {{ preview.map(d => formatDateTime(d, locale)).join(', ') }}</p>

    <div class="field-grid">
      <label class="mini-field">
        <span class="mini-label" v-text="t('backups.retention.KeepLast')" />
        <input v-model.number="policy.keepLast" class="mini-input num-input" type="number" min="0" max="1000" :disabled="disabled" />
      </label>
      <label class="mini-field">
        <span class="mini-label" v-text="t('backups.retention.MaxAgeDays')" />
        <input v-model.number="policy.maxAgeDays" class="mini-input num-input" type="number" min="0" max="3650" :disabled="disabled" />
      </label>
    </div>
    <p class="mini-hint">{{ retention }}. {{ t('backups.retention.Hint') }}</p>
    <datalist id="fugu-backup-zones">
      <option v-for="z in zones" :key="z" :value="z" />
    </datalist>
  </div>
</template>
