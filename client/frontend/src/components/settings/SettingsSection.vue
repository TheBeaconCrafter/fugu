<script setup>
// Fugu: one settings section card: title and sentence on the left, the
// fields on the right (stacked on phones). The optional "actions" slot sits
// under the fields (test buttons and the like).
defineProps({
  title: { type: String, required: true },
  description: { type: String, default: () => '' }
})
</script>

<template>
  <section class="card settings-section">
    <div class="settings-section-intro">
      <h2 class="settings-section-title" v-text="title" />
      <p v-if="description" class="settings-section-description" v-text="description" />
      <slot name="intro" />
    </div>
    <div class="settings-section-body">
      <slot />
      <div v-if="$slots.actions" class="settings-actions">
        <slot name="actions" />
      </div>
    </div>
  </section>
</template>
