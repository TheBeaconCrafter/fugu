<script setup>
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import TextField from './TextField.vue'
import { isCompleteOtp, normalizeOtp } from '@/utils/otp'

// A single field for authenticator codes. One input (instead of a box per
// digit) is what password managers (1Password, Bitwarden, browser autofill)
// and the iOS/Android code suggestions fill reliably; `complete` fires once
// the full code is there, typed, pasted or autofilled.
const props = defineProps({
  digits: { type: Number, default: () => 6 },
  disabled: { type: Boolean, default: () => false },
  id: { type: String, default: () => 'otp' },
  name: { type: String, default: () => 'totp' },
  label: { type: String, default: () => undefined },
  autofocus: { type: Boolean, default: () => true }
})
const emit = defineEmits(['update:modelValue', 'complete'])

const { t } = useI18n()
const value = ref('')
let lastCompleted = null

function onChange(e) {
  const code = normalizeOtp(e.target.value, props.digits)
  // drop spaces and letters right away, also when the model value is unchanged
  if (e.target.value !== code) e.target.value = code
  value.value = code
  emit('update:modelValue', code)
  if (isCompleteOtp(code, props.digits)) {
    if (code !== lastCompleted) {
      lastCompleted = code
      emit('complete', code)
    }
  } else {
    lastCompleted = null
  }
}
</script>

<template>
  <div class="otp-input">
    <text-field
      :id="props.id"
      :model-value="value"
      :name="props.name"
      :label="props.label || t('users.OtpCode')"
      icon="otp-code"
      autocomplete="one-time-code"
      inputmode="numeric"
      spellcheck="false"
      autocapitalize="off"
      :disabled="props.disabled"
      :autofocus="props.autofocus"
      @change="onChange"
    />
  </div>
</template>
