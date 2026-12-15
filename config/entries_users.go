package config

// Fugu user management and audit log settings. All of them are optional and editable through /api/settings.

// AuditRetentionDays is how long audit log entries are kept. 0 keeps them forever.
var AuditRetentionDays = asInt("panel.audit.retentionDays", 90)

// LockoutAttempts is how many failed logins in a row lock an account. 0 disables automatic lockouts.
var LockoutAttempts = asInt("panel.security.lockoutAttempts", 0)

// LockoutMinutes is how long an automatic lockout lasts.
var LockoutMinutes = asInt("panel.security.lockoutMinutes", 15)
