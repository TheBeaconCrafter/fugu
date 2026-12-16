import { describe, expect, it } from 'vitest'
import {
  TABS,
  buildPayload,
  changedKeys,
  coerce,
  countChanges,
  errorFromResponse,
  fallbackSchema,
  groupDescription,
  humanizeKey,
  initialValues,
  isEmailish,
  isHttpUrl,
  isSettingVisible,
  joinSentences,
  layoutTab,
  rangeText,
  normalizeSchema,
  secretPayload,
  settingId,
  settingsForTab,
  tabForSetting,
  validateAll,
  validateSetting
} from './settingsForm.js'

const schemaResponse = {
  groups: [
    { key: 'general', description: 'Panel name' },
    { key: 'security', description: 'Password policy' }
  ],
  settings: [
    { key: 'panel.settings.companyName', group: 'general', type: 'string', value: 'Fugu', default: 'Fugu' },
    { key: 'panel.settings.masterUrl', group: 'general', type: 'string', value: 'http://localhost:8080' },
    { key: 'panel.settings.defaultTheme', group: 'general', type: 'string', value: 'PufferPanel' },
    { key: 'panel.registrationEnabled', group: 'general', type: 'bool', value: true },
    { key: 'panel.security.passwordMinLength', group: 'security', type: 'int', value: 12, default: 8, min: 8, max: 72 },
    { key: 'panel.security.passwordComplexity', group: 'security', type: 'string', value: 'none', options: ['none', 'mixed', 'strong'] },
    { key: 'panel.email.provider', group: 'email', type: 'string', value: 'smtp' },
    { key: 'panel.email.from', group: 'email', type: 'string', value: 'Fugu <fugu@example.com>' },
    { key: 'panel.email.host', group: 'email', type: 'string', value: 'smtp.example.com:587' },
    { key: 'panel.email.domain', group: 'email', type: 'string', value: '' },
    { key: 'panel.email.password', group: 'email', type: 'string', secret: true, hasValue: true, value: null },
    { key: 'panel.servers.allowedTypes', group: 'servers', type: 'stringArray', value: ['minecraft-java'] },
    { key: 'panel.audit.retentionDays', type: 'int', value: 90, min: 0 },
    { key: '', type: 'string' },
    null
  ]
}

describe('normalizeSchema', () => {
  it('returns null for anything that is not a schema', () => {
    expect(normalizeSchema(undefined)).toBeNull()
    expect(normalizeSchema('<html>')).toBeNull()
    expect(normalizeSchema({ value: 'x' })).toBeNull()
  })

  it('keeps valid settings and drops broken entries', () => {
    const s = normalizeSchema(schemaResponse)
    expect(s.fallback).toBe(false)
    expect(s.settings).toHaveLength(13)
    expect(s.groups.map(g => g.key)).toEqual(['general', 'security'])
  })

  it('never keeps a secret value', () => {
    const s = normalizeSchema({ settings: [{ key: 'panel.email.key', type: 'string', value: 'leak', default: 'x' }] })
    expect(s.settings[0]).toMatchObject({ secret: true, value: null, default: null, hasValue: false })
  })

  it('copies options and bounds', () => {
    const s = normalizeSchema(schemaResponse)
    const min = s.settings.find(e => e.key === 'panel.security.passwordMinLength')
    expect(min).toMatchObject({ min: 8, max: 72, tab: 'security', id: 'security_passwordMinLength' })
    const cx = s.settings.find(e => e.key === 'panel.security.passwordComplexity')
    expect(cx.options).toEqual(['none', 'mixed', 'strong'])
  })
})

describe('tabForSetting', () => {
  it.each([
    [{ key: 'panel.settings.defaultTheme', group: 'general' }, 'appearance'],
    [{ key: 'panel.settings.themeSettings', group: 'general' }, 'appearance'],
    [{ key: 'panel.settings.companyName', group: 'general' }, 'general'],
    [{ key: 'panel.audit.retentionDays', group: '' }, 'security'],
    [{ key: 'panel.audit.retentionDays', group: 'audit' }, 'security'],
    [{ key: 'panel.security.lockoutAttempts', group: '' }, 'security'],
    [{ key: 'panel.backups.maxPerServer', group: 'backups' }, 'servers'],
    [{ key: 'panel.backups.maxPerServer', group: '' }, 'servers'],
    [{ key: 'panel.integrations.beaconlabs', group: 'integrations' }, 'integrations'],
    [{ key: 'panel.network.enable', group: 'network' }, 'integrations'],
    [{ key: 'panel.something', group: 'unknown' }, 'general']
  ])('%o goes to %s', (setting, tab) => {
    expect(tabForSetting(setting)).toBe(tab)
  })
})

describe('labels', () => {
  it('builds i18n ids and readable labels', () => {
    expect(settingId('panel.security.passwordMinLength')).toBe('security_passwordMinLength')
    expect(humanizeKey('panel.security.passwordMinLength')).toBe('Password min length')
    expect(humanizeKey('panel.registrationEnabled')).toBe('Registration enabled')
  })
})

describe('coerce', () => {
  it.each([
    [{ type: 'bool' }, 'true', true],
    [{ type: 'bool' }, 'false', false],
    [{ type: 'bool' }, true, true],
    [{ type: 'int', default: 8 }, '12', 12],
    [{ type: 'int', default: 8 }, '', 8],
    [{ type: 'int', default: 8 }, 'abc', 8],
    [{ type: 'stringArray' }, ['a', 'b'], ['a', 'b']],
    [{ type: 'stringArray' }, '["a"]', ['a']],
    [{ type: 'stringArray' }, 'a, b', ['a', 'b']],
    [{ type: 'stringArray' }, null, []],
    [{ type: 'string', default: 'x' }, null, 'x'],
    [{ type: 'string' }, 5, '5'],
    [{ type: 'string', key: 'panel.email.provider' }, '', 'none'],
    [{ type: 'string', key: 'panel.email.provider' }, 'smtp', 'smtp']
  ])('%o with %o', (setting, value, want) => {
    expect(coerce(setting, value)).toEqual(want)
  })
})

describe('validateSetting', () => {
  const int = { key: 'panel.security.passwordMinLength', type: 'int', min: 8, max: 72 }
  it.each([
    [int, 12, null],
    [int, '', 'Required'],
    [int, 7, 'Min'],
    [int, 73, 'Max'],
    [int, 8.5, 'WholeNumber'],
    [{ key: 'panel.security.passwordComplexity', type: 'string', options: ['none', 'mixed'] }, 'strong', 'Option'],
    [{ key: 'panel.settings.masterUrl', type: 'string' }, 'localhost:8080', 'Url'],
    [{ key: 'panel.settings.masterUrl', type: 'string' }, '', 'Required'],
    [{ key: 'panel.settings.masterUrl', type: 'string' }, 'https://panel.example.com', null],
    [{ key: 'panel.settings.companyName', type: 'string' }, '  ', 'Required'],
    [{ key: 'panel.email.from', type: 'string' }, 'nope', 'Email'],
    [{ key: 'panel.settings.themeSettings', type: 'string' }, '{bad', 'Json'],
    [{ key: 'panel.servers.allowedTypes', type: 'stringArray' }, ['a', ' '], 'EmptyEntry'],
    [{ key: 'panel.servers.allowedTypes', type: 'stringArray' }, [], null],
    [{ key: 'panel.email.password', type: 'string', secret: true }, '', null]
  ])('%o = %o', (setting, value, want) => {
    expect(validateSetting(setting, value)).toBe(want)
  })

  it('requires the fields of the chosen email provider', () => {
    const host = { key: 'panel.email.host', type: 'string' }
    expect(validateSetting(host, '', { 'panel.email.provider': 'smtp' })).toBe('Required')
    expect(validateSetting(host, '', { 'panel.email.provider': 'mailgun' })).toBeNull()
    const user = { key: 'panel.email.username', type: 'string' }
    expect(validateSetting(user, '', { 'panel.email.provider': 'smtp' })).toBeNull()
  })
})

describe('helpers', () => {
  it.each([
    ['http://a.b', true], ['https://a.b:8080/x', true], ['ftp://a.b', false], ['a.b', false], ['', false]
  ])('isHttpUrl(%s)', (v, want) => expect(isHttpUrl(v)).toBe(want))

  it.each([
    ['a@b.c', true], ['Fugu <a@b.c>', true], ['a@b', false], ['a b@c.d', false]
  ])('isEmailish(%s)', (v, want) => expect(isEmailish(v)).toBe(want))

  it('shows email fields of the chosen provider only', () => {
    const v = { 'panel.email.provider': 'mailgun' }
    expect(isSettingVisible({ key: 'panel.email.domain' }, v)).toBe(true)
    expect(isSettingVisible({ key: 'panel.email.host' }, v)).toBe(false)
    expect(isSettingVisible({ key: 'panel.email.provider' }, v)).toBe(true)
    expect(isSettingVisible({ key: 'panel.email.newThing' }, v)).toBe(true)
    expect(isSettingVisible({ key: 'panel.settings.companyName' }, v)).toBe(true)
  })
})

describe('drafts and payloads', () => {
  const schema = normalizeSchema(schemaResponse)

  it('initialValues skips secrets and coerces', () => {
    const v = initialValues(schema)
    expect(v['panel.email.password']).toBeUndefined()
    expect(v['panel.security.passwordMinLength']).toBe(12)
    expect(v['panel.servers.allowedTypes']).toEqual(['minecraft-java'])
  })

  it('validateAll checks only visible settings', () => {
    const v = { ...initialValues(schema), 'panel.email.provider': 'mailgun', 'panel.security.passwordMinLength': 3 }
    const errors = validateAll(schema, v)
    expect(errors).toEqual({ 'panel.security.passwordMinLength': 'Min', 'panel.email.domain': 'Required' })
  })

  it('buildPayload sends changed keys and edited secrets only', () => {
    const initial = initialValues(schema)
    const draft = { ...initial, 'panel.security.passwordMinLength': '16', 'panel.servers.allowedTypes': ['a', 'b'] }
    const payload = buildPayload(schema, initial, draft, { 'panel.email.password': { mode: 'set', value: 'hunter2' } })
    expect(payload).toEqual({
      'panel.security.passwordMinLength': 16,
      'panel.servers.allowedTypes': ['a', 'b'],
      'panel.email.password': 'hunter2'
    })
    expect(countChanges(initial, draft, { 'panel.email.password': { mode: 'set', value: 'hunter2' } })).toBe(3)
  })

  it('changedKeys compares arrays by value', () => {
    expect(changedKeys({ a: ['x'], b: 1 }, { a: ['x'], b: 1 })).toEqual([])
    expect(changedKeys({ a: ['x'] }, { a: ['x', 'y'] })).toEqual(['a'])
  })

  it('secretPayload ignores empty and untouched secrets', () => {
    expect(secretPayload({ a: { mode: 'set', value: '' }, b: { mode: 'clear' }, c: null, d: { mode: 'set', value: 's' } }))
      .toEqual({ b: '', d: 's' })
  })

  it('tab helpers', () => {
    expect(settingsForTab(schema, 'security').map(s => s.key)).toEqual(['panel.security.passwordMinLength', 'panel.security.passwordComplexity', 'panel.audit.retentionDays'])
    expect(settingsForTab(null, 'security')).toEqual([])
    expect(groupDescription(schema, 'security')).toBe('Password policy')
    expect(groupDescription(schema, 'audit')).toBe('')
  })
})

describe('fallbackSchema', () => {
  it('uses upstream keys and hides secret values', () => {
    const s = fallbackSchema({ 'panel.settings.companyName': 'Old', 'panel.email.password': 'pw', 'panel.email.key': '' })
    expect(s.fallback).toBe(true)
    expect(s.settings.find(e => e.key === 'panel.settings.companyName').value).toBe('Old')
    expect(s.settings.find(e => e.key === 'panel.email.password')).toMatchObject({ value: null, hasValue: true })
    expect(s.settings.find(e => e.key === 'panel.email.key').hasValue).toBe(false)
    expect(s.settings.find(e => e.key === 'panel.settings.defaultTheme').tab).toBe('appearance')
    expect(s.settings.find(e => e.key === 'panel.audit.retentionDays')).toBeUndefined()
  })

  it('keeps optional keys the panel answered', () => {
    const s = fallbackSchema({ 'panel.audit.retentionDays': 30, 'panel.security.lockoutAttempts': 0 })
    expect(s.settings.find(e => e.key === 'panel.audit.retentionDays')).toMatchObject({ value: 30, tab: 'security', min: 0 })
    expect(s.settings.find(e => e.key === 'panel.security.lockoutAttempts').tab).toBe('security')
  })
})

describe('errorFromResponse', () => {
  it('maps ErrSettingInvalid metadata', () => {
    expect(errorFromResponse({ response: { error: { code: 'ErrSettingInvalid', metadata: { setting: 'panel.x', reason: 'too long' } } } }))
      .toEqual({ 'panel.x': 'too long' })
    expect(errorFromResponse({})).toEqual({})
  })
})

describe('layoutTab', () => {
  const schema = normalizeSchema({
    settings: [
      { key: 'panel.security.passwordComplexity', group: 'security', type: 'string' },
      { key: 'panel.security.passwordMinLength', group: 'security', type: 'int' },
      { key: 'panel.security.lockoutMinutes', type: 'int' },
      { key: 'panel.security.brandNew', group: 'security', type: 'bool' }
    ]
  })

  it('orders settings by section and keeps unknown ones in "other"', () => {
    const sections = layoutTab(schema, 'security')
    expect(sections.map(s => s.id)).toEqual(['passwords', 'logins', 'other'])
    expect(sections[0].settings.map(s => s.key)).toEqual(['panel.security.passwordMinLength', 'panel.security.passwordComplexity'])
    expect(sections[2].settings.map(s => s.key)).toEqual(['panel.security.brandNew'])
  })

  it('shows the network settings as their own Integrations section', () => {
    const network = normalizeSchema({
      settings: [
        { key: 'panel.network.pluginAutoUpdateHours', group: 'network', type: 'int' },
        { key: 'panel.network.jobConcurrency', group: 'network', type: 'int' },
        { key: 'panel.network.enable', group: 'network', type: 'bool' },
        { key: 'panel.network.portRange', group: 'network', type: 'string' },
        { key: 'panel.network.artifactCacheMB', group: 'network', type: 'int' }
      ]
    })
    expect(layoutTab(network, 'general')).toEqual([])
    const sections = layoutTab(network, 'integrations')
    expect(sections.map(s => s.id)).toEqual(['network'])
    expect(sections[0].settings.map(s => s.key)).toEqual(['panel.network.enable', 'panel.network.portRange', 'panel.network.artifactCacheMB', 'panel.network.jobConcurrency', 'panel.network.pluginAutoUpdateHours'])
  })

  it('returns nothing for an empty tab', () => {
    expect(layoutTab(schema, 'integrations')).toEqual([])
    expect(layoutTab(null, 'general')).toEqual([])
  })
})

describe('rangeText', () => {
  const t = (k, p) => `${k}:${Object.values(p).join('-')}`
  it.each([
    [{ min: 8, max: 72 }, 'settings.range.Between:8-72'],
    [{ min: 0 }, 'settings.range.AtLeast:0'],
    [{ max: 5 }, 'settings.range.AtMost:5'],
    [{}, '']
  ])('%o', (s, want) => expect(rangeText(s, t)).toBe(want))
})

describe('joinSentences', () => {
  it.each([
    [['0 turns it off', 'Between 0 and 10.'], '0 turns it off. Between 0 and 10.'],
    [['Done.', 'Next.'], 'Done. Next.'],
    [['', 'Only.'], 'Only.'],
    [['Only', ''], 'Only'],
    [[undefined], '']
  ])('%o', (parts, want) => expect(joinSentences(...parts)).toBe(want))
})

describe('tabs without duplicates of their own pages', () => {
  it('has no audit or backups tab (they live at /audit and /backups)', () => {
    expect(TABS).not.toContain('audit')
    expect(TABS).not.toContain('backups')
  })
})
