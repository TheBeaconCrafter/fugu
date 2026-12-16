<script setup>
import { inject, onMounted, ref } from 'vue'
import { groupSteps, diff } from '@/utils/network'
import Icon from '@/components/ui/Icon.vue'
import Btn from '@/components/ui/Btn.vue'
defineProps({ review: { type: Object, required: true } })
defineEmits(['confirm', 'close'])
const { l, busy } = inject('network'),
  dialog = ref()
onMounted(() => dialog.value.showModal())
</script>
<template>
  <dialog ref="dialog" class="box" @cancel.prevent="!busy && $emit('close')">
    <h2>{{ l('review') }} · {{ review.action }}</h2>
    <p v-if="review.changed" role="alert">{{ l('changed') }}</p>
    <p v-for="w in [...(review.warnings || []), ...(review.plan.warnings || [])]" :key="w.message || w">
      {{ w.message || w }}
    </p>
    <pre v-for="(c, i) in review.changes" :key="i">{{ c.summary || c.path }} {{ diff(c) }}</pre>
    <section v-for="(steps, k) in groupSteps(review.plan.steps)" :key="k">
      <h3>{{ steps[0].name || k }}</h3>
      <div v-for="(step, i) in steps" :key="i">
        <strong v-if="step.skip">{{ l('skip') }}</strong>
        <p v-for="n in step.notes" :key="n">{{ n }}</p>
        <div v-for="(c, j) in step.changes" :key="j">
          <Icon v-if="c.kind === 'backup'" name="backup" />
          {{ c.path }} {{ c.summary }}
          <pre v-if="c.before || c.after">{{ diff(c) }}</pre>
          <small v-if="c.truncated">{{ l('truncated') }}</small>
        </div>
        <pre v-for="cmd in step.commands" :key="cmd">{{ cmd }}</pre>
      </div>
    </section>
    <footer class="bar">
      <Btn :disabled="busy" @click="$emit('close')">{{ l('cancel') }}</Btn><Btn
        color="primary"
        :disabled="busy || (!review.save && !review.plan.hash)"
        @click="$emit('confirm')"
        >{{ l('confirm') }}</Btn
      >
    </footer>
  </dialog>
</template>
