<script setup>
import { inject } from 'vue'
import BrandMark from '@/components/ui/BrandMark.vue'

// Centered card used by the login, registration and invite pages.
defineProps({
  title: { type: String, required: true },
  subtitle: { type: String, default: () => undefined }
})

const config = inject('config')
const brandName = config.branding.isDefault ? undefined : config.branding.name
</script>

<template>
  <div class="page auth-page">
    <div class="auth-card card">
      <div class="auth-brand">
        <brand-mark :wordmark="false" :name="brandName" />
      </div>
      <div class="auth-heading">
        <h1 class="auth-title" v-text="title" />
        <p v-if="subtitle" class="auth-subtitle" v-text="subtitle" />
      </div>
      <slot />
      <div v-if="$slots.footer" class="auth-footer">
        <slot name="footer" />
      </div>
    </div>
  </div>
</template>
