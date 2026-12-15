// i18n glue for the pure helpers in utils/cron.js and utils/automations.js.
import { describeCron } from '@/utils/cron'
import { eventKey, prettyGoDuration, stepSummary, targetSummary } from '@/utils/automations'

export function cronText(t, expr) {
  const d = describeCron(expr)
  const params = { ...d.params }
  if (params.days) params.days = params.days.map(day => t('automations.cron.days.' + day)).join(', ')
  return t('automations.cron.describe.' + d.key, params)
}

export function eventText(t, te, name) {
  const k = 'automations.events.' + eventKey(name)
  return te(k) ? t(k) : name
}

export function triggerText(t, te, trigger) {
  if (!trigger) return ''
  if (trigger.type === 'event') return eventText(t, te, trigger.event)
  return cronText(t, trigger.cron)
}

// "Daily at 04:00 · +1" for lists
export function triggersText(t, te, triggers) {
  const list = triggers || []
  if (list.length === 0) return t('automations.trigger.manualOnly')
  const first = triggerText(t, te, list[0])
  return list.length > 1 ? `${first} · +${list.length - 1}` : first
}

export function targetsText(t, targets) {
  return targetSummary(targets)
    .map(p => t('automations.targetSummary.' + p.key, { n: p.n, value: p.value }, p.n || 1))
    .join(' · ')
}

function enumLabel(t, te, field, value) {
  const k = `automations.enum.${field}.${value}`
  return te(k) ? t(k) : value
}

// stepSummary with translated enum values ("Stop", "Offline · 2m")
export function stepSummaryText(t, te, step, automations = []) {
  const p = step.params || {}
  switch (step.type) {
    case 'power': return p.action ? enumLabel(t, te, 'action', p.action) : ''
    case 'waitUntil': return p.state ? enumLabel(t, te, 'state', p.state) + (p.timeout ? ' · ' + prettyGoDuration(p.timeout) : '') : ''
    case 'condition':
      if (p.check && p.check !== 'players') return enumLabel(t, te, 'check', p.check)
      return stepSummary(step, automations)
    default: return stepSummary(step, automations)
  }
}
