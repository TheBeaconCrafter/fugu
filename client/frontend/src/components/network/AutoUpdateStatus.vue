<script setup>
// compact GET /autoupdate summary for the Blueprints page
import { computed, inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { waitingCounts, waitingItems } from '@/utils/networkAutoUpdate'
const { net, run, l, has, openJob } = inject('network')
const { t, locale } = useI18n()
const status = ref(net.cached('getAutoUpdate'))
const waiting = computed(() => waitingItems(status.value?.pending))
const counts = computed(() => waitingCounts(status.value?.pending))
const tracked = computed(() => new Set((status.value?.blueprints || []).flatMap((b) => b.servers || [])).size)
const when = (date) => ({ text: formatRelativeTime(date, locale.value), title: formatDateTime(date, locale.value) })
const load = () =>
  run(async () => {
    status.value = await net.getAutoUpdate()
  })
onMounted(load)
defineExpose({ load })
</script>
<template>
  <section v-if="status" class="box autoupdate-status">
    <div class="bar">
      <h3>{{ l('pluginAutoUpdate') }}</h3>
      <span v-if="status.intervalHours">{{ t('network.autoUpdateEvery', status.intervalHours) }}</span>
      <span v-else
        >{{ l('autoUpdateManual') }}
        <router-link v-if="has('settings.edit')" to="/settings#integrations">{{ l('autoUpdateSettings') }}</router-link></span
      >
      <span v-if="status.lastCheck" :title="when(status.lastCheck).title"
        >{{ l('lastCheck') }} {{ when(status.lastCheck).text }}</span
      >
      <span v-if="status.nextCheck" :title="when(status.nextCheck).title"
        >{{ l('nextCheck') }} {{ when(status.nextCheck).text }}</span
      >
      <button v-if="status.lastJob" class="link" @click="openJob(status.lastJob.id)">
        {{ t('network.lastJob', { id: status.lastJob.id }) }} · {{ status.lastJob.status }}
      </button>
    </div>
    <p v-if="!status.blueprints?.length">{{ l('autoUpdateNone') }}</p>
    <p v-else>
      {{ t('network.autoUpdateBlueprints', status.blueprints.length) }} · {{ t('network.autoUpdateServers', tracked) }}
    </p>
    <details v-if="waiting.length">
      <summary>
        {{ l('autoUpdateWaiting') }} ·
        {{ ['staged', 'pending', 'held'].filter((k) => counts[k]).map((k) => counts[k] + ' ' + l('autoUpdateStatus.' + k)).join(', ') }}
      </summary>
      <ul class="waiting">
        <li v-for="(w, i) in waiting" :key="w.serverId + w.plugin + i">
          <span
            ><strong>{{ w.plugin }}</strong> {{ l('autoUpdateOn') }} {{ w.name }} · {{ w.from || '—' }} →
            {{ w.to || '—' }}</span
          >
          <span class="chip">{{ l('autoUpdateStatus.' + w.status) }}</span>
          <small>{{ w.message || l('autoUpdateWhy.' + w.status) }}</small>
        </li>
      </ul>
    </details>
  </section>
</template>
