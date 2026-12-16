<script setup>
import { ref, inject, onMounted, onUnmounted } from 'vue'
import { active, poll } from '@/utils/network'
import Btn from '@/components/ui/Btn.vue'
const props = defineProps({ id: { type: Number, required: true } })
const emit = defineEmits(['close'])
const { net, edit, l, refresh, preview, fail } = inject('network')
const job = ref(),
  dialog = ref(),
  selected = ref([]),
  failed = ref(false)
onMounted(() => dialog.value.showModal())
const stop = poll(
  () => net.getJob(props.id),
  (j) => {
    job.value = j
    if (!active(j)) refresh()
    return active(j)
  },
  (e) => {
    failed.value = true
    fail(e)
  }
)
onUnmounted(stop)
function change(cancel) {
  const ids = selected.value
  preview(
    l(cancel ? 'cancelJob' : 'rollback'),
    {
      job: props.id,
      steps: cancel
        ? []
        : job.value.steps.filter((s) => s.canUndo && (!ids.length || ids.includes(s.id))).map((s) => s.name)
    },
    async () => {
      const result = cancel ? await net.cancelJob(props.id) : await net.rollbackJob(props.id, ids)
      emit('close')
      return result
    }
  )
}
</script>
<template>
  <dialog ref="dialog" class="box" @cancel="$emit('close')">
    <div class="bar">
      <h2>#{{ id }} {{ job?.summary || job?.action }}</h2>
      <Btn @click="$emit('close')">{{ l('close') }}</Btn>
    </div>
    <p v-if="failed">{{ l('unavailable') }}</p>
    <template v-if="job"
      ><p>{{ job.status }} · {{ job.done }} / {{ job.total }}</p>
      <div v-for="s in job.steps" :key="s.id" class="step">
        <label
          ><input v-if="edit && s.canUndo && !active(job)" v-model="selected" type="checkbox" :value="s.id" />
          {{ s.name }} · {{ s.status }}</label
        >
        <p>{{ s.message }}</p>
        <details v-if="s.log">
          <summary>{{ l('logs') }}</summary>
          <pre>{{ s.log }}</pre>
        </details>
      </div>
      <Btn v-if="edit && active(job)" @click="change(true)">{{ l('cancelJob') }}</Btn>
      <Btn v-else-if="edit && job.steps?.some((s) => s.canUndo)" @click="change(false)"
        >{{ l('rollback') }} · {{ selected.length || l('all') }}</Btn
      >
    </template>
  </dialog>
</template>
