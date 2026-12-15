<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

// Checklist of the plugin's database tables: { punishments: true, ... }
const props = defineProps({
  tables: { type: Object, default: () => ({}) }
})
const { t } = useI18n()
const rows = computed(() => Object.keys(props.tables || {}).sort().map(name => ({ name, ok: !!props.tables[name] })))
const found = computed(() => rows.value.filter(r => r.ok).length)
</script>

<template>
  <div class="bl-tables">
    <p class="bl-tables-summary" v-text="t('beaconlabs.TablesFound', { found, total: rows.length })" />
    <ul class="bl-tables-list">
      <li v-for="r in rows" :key="r.name" :class="['bl-table-item', r.ok ? 'is-ok' : 'is-missing']" :title="r.ok ? t('beaconlabs.TableOk') : t('beaconlabs.TableMissing')">
        <span :class="['status-dot', r.ok ? 'is-online' : '']" />
        <span class="truncate" v-text="r.name" />
      </li>
    </ul>
  </div>
</template>
