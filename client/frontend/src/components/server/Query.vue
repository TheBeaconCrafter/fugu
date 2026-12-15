<script setup>
import { ref, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  server: { type: Object, required: true }
})

const { t } = useI18n()

const data = ref({})

let task = null
onMounted(async () => {
  if (await props.server.canQuery()) {
    task = setInterval(async () => {
      data.value = await props.server.getQuery()
    }, 30000)
    data.value = await props.server.getQuery()
  }
})

onUnmounted(() => {
  if (task) clearInterval(task)
})
</script>

<template>
  <div class="query">
    <div v-if="data.minecraft" class="minecraft">
      <div class="meter-label">
        <span class="playerCountText">{{ t('servers.NumPlayersOnline', {current: data.minecraft.numPlayers, max: data.minecraft.maxPlayers}) }}</span>
      </div>
      <div class="meter playerCountBar" role="meter" :aria-valuenow="data.minecraft.numPlayers" aria-valuemin="0" :aria-valuemax="data.minecraft.maxPlayers" :style="{ '--value': (data.minecraft.maxPlayers ? data.minecraft.numPlayers / data.minecraft.maxPlayers * 100 : 0) + '%' }">
        <div class="meter-fill" />
      </div>
      <ul v-if="(data.minecraft.players || []).length > 0" class="players cluster">
        <li v-for="player in data.minecraft.players || []" :key="player" class="badge" v-text="player" />
      </ul>
    </div>
  </div>
</template>
