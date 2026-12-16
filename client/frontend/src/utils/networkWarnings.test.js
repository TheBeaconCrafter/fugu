import { expect, it } from 'vitest'
import { warningGroups, warningTitle } from './networkWarnings'

it('groups by kind and puts the highest severity first without changing source order', () => {
  const warnings = [
    'plugin-drift',
    'server-error',
    'version-drift',
    'proxy-error',
    'not-on-proxy',
    'plugin-drift',
    'temporary-expiring',
    'unknown'
  ].map((kind, i) => ({
    kind,
    severity: ['info', 'warning', 'warning', 'error'][i] || 'info'
  }))
  const groups = warningGroups(warnings)
  expect(groups.map((g) => g.key)).toEqual([
    'errors',
    'version-drift',
    'temporary',
    'plugin-drift',
    'not-on-proxy',
    'other'
  ])
  expect(groups[0].items).toEqual([warnings[3], warnings[1]])
  expect(groups[3].items).toEqual([warnings[0], warnings[5]])
  expect(warningGroups(null)).toEqual([])
})

it('omits version lists only for drift and preserves other details', () => {
  const message = 'Example has 3 versions: a, b, c'
  expect(warningTitle({ kind: 'plugin-drift', message })).toBe('Example has 3 versions')
  expect(warningTitle({ kind: 'version-drift', message: 'Paper' })).toBe('Paper')
  expect(warningTitle({ kind: 'server-error', message })).toBe(message)
})
