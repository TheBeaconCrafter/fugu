// One-time code input helpers (components/ui/OtpInput.vue).

// Digits of a typed, pasted or autofilled code: password managers and the
// clipboard often bring spaces or dashes ("123 456", "123-456"), those are
// dropped. Anything past `digits` is cut off.
export function normalizeOtp(value, digits = 6) {
  return String(value ?? '').replace(/\D/g, '').slice(0, digits)
}

// true when the value is a full authenticator code, i.e. ready to submit
export function isCompleteOtp(value, digits = 6) {
  return new RegExp(`^\\d{${digits}}$`).test(String(value ?? ''))
}

// Recovery codes are letters and digits; they keep their characters but lose
// surrounding and inner whitespace.
export function normalizeRecoveryCode(value) {
  return String(value ?? '').replace(/\s+/g, '')
}
