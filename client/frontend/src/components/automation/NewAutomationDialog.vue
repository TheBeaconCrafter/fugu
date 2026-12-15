<script setup>
import { ref, inject, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'

// "New automation": start blank or from one of the built-in templates.
const props = defineProps({
  modelValue: { type: Boolean, required: true }
})
const emit = defineEmits(['update:modelValue'])

const { t } = useI18n()
const api = inject('api')
const router = useRouter()
const templates = ref(null)

watch(() => props.modelValue, async open => {
  if (!open || templates.value !== null) return
  try {
    templates.value = (await api.automation.getTemplates()) || []
  } catch {
    templates.value = []
  }
}, { immediate: true })

function pick(key) {
  emit('update:modelValue', false)
  router.push({ name: 'AutomationCreate', query: key ? { template: key } : {} })
}

function stepCount(tpl) {
  return ((tpl.automation && tpl.automation.steps) || []).length
}
</script>

<template>
  <overlay :model-value="modelValue" closable :title="t('automations.New')" class="automation-new-dialog" @update:modelValue="emit('update:modelValue', $event)">
    <ul class="item-list template-choices">
      <li>
        <button type="button" class="item-row" @click="pick(null)">
          <span class="item-text">
            <span class="item-title" v-text="t('automations.Blank')" />
            <span class="item-sub text-subtle" v-text="t('automations.BlankDescription')" />
          </span>
          <icon name="chevron-right" class="chevron" />
        </button>
      </li>
      <template v-if="templates === null">
        <li v-for="i in 3" :key="i" class="item-row"><span class="skeleton" style="width: 60%" /></li>
      </template>
      <li v-for="tpl in templates || []" :key="tpl.key">
        <button type="button" :class="['item-row', 'template-' + tpl.key]" @click="pick(tpl.key)">
          <span class="item-text">
            <span class="item-title">{{ tpl.name }} <span class="text-subtle step-count">{{ t('automations.StepCount', { n: stepCount(tpl) }, stepCount(tpl)) }}</span></span>
            <span class="item-sub text-subtle" v-text="tpl.description" />
          </span>
          <icon name="chevron-right" class="chevron" />
        </button>
      </li>
    </ul>
  </overlay>
</template>
