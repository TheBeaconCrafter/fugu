<script setup>
import { inject, onMounted, ref } from 'vue'
import Btn from '@/components/ui/Btn.vue'
import { addressRequest } from '@/utils/network'
const { net, run, edit, l } = inject('network')
const nodes = ref()
const draft = ref()
const saving = ref(false)
onMounted(() =>
  run(async () => {
    nodes.value = (await net.getNetworkNodes()) || []
  })
)
async function save(node) {
  saving.value = true
  await run(async () => {
    const updated = await net.setNodeAddresses(node.nodeId, addressRequest(draft.value.text))
    Object.assign(node, updated)
    draft.value = null
  })
  saving.value = false
}
</script>
<template>
  <section v-for="node in nodes" :key="node.nodeId" class="box">
    <div class="bar">
      <h3>{{ node.name }}</h3>
      <button
        v-if="edit && !draft"
        class="link"
        @click="draft = { id: node.nodeId, text: (node.addresses || []).join('\n') }"
      >
        {{ l('editAddresses') }}
      </button>
    </div>
    <div v-if="node.known?.length" class="bar">
      <span v-for="a in node.known" :key="a.address + a.source"
        >{{ a.address }} <span class="chip">{{ a.source === 'node address' ? l('extraSource') : a.source }}</span></span
      >
    </div>
    <p v-else>{{ l('noAddresses') }}</p>
    <template v-if="draft?.id === node.nodeId">
      <p>{{ l('extraHint') }}</p>
      <textarea v-model="draft.text" rows="3" cols="40" :disabled="saving" :aria-label="l('extraAddresses')" />
      <div class="bar">
        <Btn color="primary" :disabled="saving" @click="save(node)">{{ l('saveAddresses') }}</Btn>
        <Btn :disabled="saving" @click="draft = null">{{ l('cancel') }}</Btn>
      </div>
    </template>
  </section>
  <p v-if="nodes && !nodes.length">{{ l('noNodes') }}</p>
</template>
<style scoped>
section {
  overflow-wrap: anywhere;
}
button.link {
  margin-left: auto;
}
textarea {
  box-sizing: border-box;
}
</style>
