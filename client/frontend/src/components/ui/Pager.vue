<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatCount } from '@/utils/format'
import Icon from './Icon.vue'
import { pageRange } from '@/utils/users'

// "1-20 of 134", a page size select and previous / next. Emits the new page
// and limit; the parent owns the state (usually in the route query).
const props = defineProps({
  paging: { type: Object, default: () => ({}) },
  shown: { type: Number, default: 0 },
  limit: { type: Number, default: 20 },
  sizes: { type: Array, default: () => [20, 50, 100] }
})
const emit = defineEmits(['update:page', 'update:limit'])
const { t, locale } = useI18n()
const n = v => formatCount(v, locale.value)

const range = computed(() => pageRange({ pageSize: props.limit, ...props.paging }, props.shown))
</script>

<template>
  <nav v-if="range.pages > 1 || range.page > 1 || sizes.some(size => size < range.total)" class="pager" :aria-label="t('users.pager.Label')">
    <span class="pager-range">
      <template v-if="range.total > 0">{{ t('users.pager.Range', { from: n(range.from), to: n(range.to), total: n(range.total) }) }}</template>
      <template v-else>{{ t('users.pager.Empty') }}</template>
    </span>
    <label class="pager-size">
      <span v-text="t('users.pager.PerPage')" />
      <select :value="limit" @change="emit('update:limit', Number($event.target.value))">
        <option v-for="s in sizes" :key="s" :value="s" v-text="s" />
      </select>
    </label>
    <div v-if="range.pages > 1 || range.page > 1" class="pager-buttons">
      <button type="button" class="pager-button" :disabled="range.page <= 1" :aria-label="t('users.pager.Previous')" :data-tooltip="t('users.pager.Previous')" @click="emit('update:page', range.page - 1)"><icon name="chevron-left" /></button>
      <span class="pager-page" v-text="t('users.pager.Page', { page: n(range.page), pages: n(range.pages) })" />
      <button type="button" class="pager-button" :disabled="range.page >= range.pages" :aria-label="t('users.pager.Next')" :data-tooltip="t('users.pager.Next')" @click="emit('update:page', range.page + 1)"><icon name="chevron-right" /></button>
    </div>
  </nav>
</template>
