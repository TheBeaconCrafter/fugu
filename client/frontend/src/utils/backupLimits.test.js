import { describe, expect, it } from 'vitest'
import { hasLimits, limitFields, parseLimits, storageLabel } from './backupLimits'

describe('backup limits', () => {
  it('fills the editor from a user', () => {
    expect(limitFields({ maxBackups: 3, maxBackupStorageMb: 2048 })).toEqual({ backups: '3', storageGb: '2' })
    expect(limitFields({ maxBackupStorageMb: 1536 })).toEqual({ backups: '', storageGb: '1.5' })
    expect(limitFields({})).toEqual({ backups: '', storageGb: '' })
    for (const mb of [1, 500, 1000, 10000, 2049]) {
      expect(parseLimits(limitFields({ maxBackupStorageMb: mb })).maxBackupStorageMb).toBe(mb)
    }
  })

  it('reads the editor, empty fields meaning no limit', () => {
    expect(parseLimits({ backups: '3', storageGb: '2' })).toEqual({ maxBackups: 3, maxBackupStorageMb: 2048 })
    expect(parseLimits({ backups: '', storageGb: '0,5' })).toEqual({ maxBackups: 0, maxBackupStorageMb: 512 })
    expect(parseLimits({ backups: ' ', storageGb: '' })).toEqual({ maxBackups: 0, maxBackupStorageMb: 0 })
  })

  it('refuses what is not a limit', () => {
    expect(parseLimits({ backups: '2.5', storageGb: '' })).toBeNull()
    expect(parseLimits({ backups: '-1', storageGb: '' })).toBeNull()
    expect(parseLimits({ backups: '', storageGb: 'lots' })).toBeNull()
    expect(parseLimits({ backups: '', storageGb: '0.0001' })).toBeNull()
  })

  it('labels sizes', () => {
    expect(storageLabel(500)).toBe('500 MB')
    expect(storageLabel(2048)).toBe('2 GB')
    expect(storageLabel(1536)).toBe('1.5 GB')
    expect(storageLabel(0)).toBe('')
  })

  it('knows when a user is limited', () => {
    expect(hasLimits({ maxBackups: 1 })).toBe(true)
    expect(hasLimits({ maxBackupStorageMb: 10 })).toBe(true)
    expect(hasLimits({})).toBe(false)
    expect(hasLimits(null)).toBe(false)
  })
})
