<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import { pageInfo } from '@/utils/beaconlabs'

const props = defineProps({
  total: { type: Number, default: () => 0 },
  limit: { type: Number, default: () => 50 },
  offset: { type: Number, default: () => 0 }
})
const emit = defineEmits(['update:offset'])
const { t } = useI18n()
const info = computed(() => pageInfo(props.total, props.limit, props.offset))
</script>

<template>
  <div v-if="total > 0" class="bl-pager">
    <span class="bl-pager-range" v-text="t('beaconlabs.PageRange', { from: info.from, to: info.to, total: total.toLocaleString() })" />
    <div v-if="info.pages > 1" class="bl-pager-buttons">
      <button type="button" class="bl-icon-btn" :disabled="!info.hasPrev" :aria-label="t('beaconlabs.PrevPage')" @click="emit('update:offset', Math.max(0, info.offset - limit))"><icon name="chevron-left" /></button>
      <span class="bl-pager-page" v-text="t('beaconlabs.PageOf', { page: info.page, pages: info.pages })" />
      <button type="button" class="bl-icon-btn" :disabled="!info.hasNext" :aria-label="t('beaconlabs.NextPage')" @click="emit('update:offset', info.offset + limit)"><icon name="chevron-right" /></button>
    </div>
  </div>
</template>
