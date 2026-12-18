// Per-user backup limits on a server (docs/features/server-access.md): how many backups a user keeps and how
// much space they may take. 0 or unset means no limit.

// The text fields of the limit editor for a user.
export function limitFields(user) {
  const mb = (user && user.maxBackupStorageMb) || 0
  return {
    backups: user && user.maxBackups ? String(user.maxBackups) : '',
    // four decimals keep every whole MB when read back (1 MB is 0.001 GB, not 0)
    storageGb: mb ? String(parseFloat((mb / 1024).toFixed(4))) : ''
  }
}

// Reads the editor's fields: { maxBackups, maxBackupStorageMb } with 0 for an empty field, or null when a field
// is not a whole number of backups or a positive size.
export function parseLimits(fields) {
  const backups = String(fields.backups ?? '').trim()
  const gb = String(fields.storageGb ?? '').trim().replace(',', '.')
  const maxBackups = backups === '' ? 0 : Number(backups)
  const storage = gb === '' ? 0 : Number(gb)
  if (!Number.isInteger(maxBackups) || maxBackups < 0) return null
  if (!Number.isFinite(storage) || storage < 0) return null
  const maxBackupStorageMb = Math.round(storage * 1024)
  if (storage > 0 && maxBackupStorageMb === 0) return null
  return { maxBackups, maxBackupStorageMb }
}

// A size limit in MB as people read it: "2 GB", "1.5 GB", "500 MB".
export function storageLabel(mb) {
  if (!mb) return ''
  if (mb < 1024) return `${mb} MB`
  return `${Math.round((mb / 1024) * 100) / 100} GB`
}

// True when a user has any backup limit.
export function hasLimits(user) {
  return !!(user && (user.maxBackups > 0 || user.maxBackupStorageMb > 0))
}
