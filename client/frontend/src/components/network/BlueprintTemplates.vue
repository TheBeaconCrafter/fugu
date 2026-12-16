<script setup>
// "New from template": built-in blueprint templates (GET/POST /blueprint-templates)
import { computed, inject, nextTick, ref } from 'vue'
import { missingSecrets } from '@/utils/networkAutoUpdate'
import Btn from '@/components/ui/Btn.vue'
const emit = defineEmits(['created'])
const { net, run, l, busy } = inject('network')
const dialog = ref(),
  templates = ref(),
  secrets = ref([]),
  chosen = ref(),
  form = ref({ name: '', display: '' }),
  values = ref({}),
  error = ref('')
const missing = computed(() => missingSecrets(chosen.value, secrets.value))
const validName = computed(() => !form.value.name || /^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$/.test(form.value.name))
function show() {
  chosen.value = null
  error.value = ''
  nextTick(() => dialog.value.showModal())
  run(async () => {
    const [list, set] = await Promise.all([net.getBlueprintTemplates(), net.getSecrets()])
    templates.value = list || []
    secrets.value = set || []
  })
}
function pick(template) {
  chosen.value = template
  form.value = { name: template.name, display: template.display }
  values.value = {}
  error.value = ''
}
async function attempt(fn) {
  error.value = ''
  busy.value = true
  try {
    return await fn()
  } catch (e) {
    error.value = e.msg || e.message || l('failed')
  } finally {
    busy.value = false
  }
}
const saveSecret = (name) =>
  attempt(async () => {
    await net.setSecret(name, values.value[name])
    values.value[name] = ''
    secrets.value = (await net.getSecrets()) || []
  })
const create = () =>
  attempt(async () => {
    const data = {}
    if (form.value.name && form.value.name !== chosen.value.name) data.name = form.value.name
    if (form.value.display && form.value.display !== chosen.value.display) data.display = form.value.display
    const blueprint = await net.createFromTemplate(chosen.value.id, data)
    dialog.value.close()
    emit('created', blueprint)
  })
</script>
<template>
  <Btn @click="show">{{ l('newFromTemplate') }}</Btn>
  <dialog ref="dialog" class="box templates">
    <div class="bar">
      <h2>{{ chosen ? chosen.display || chosen.name : l('newFromTemplate') }}</h2>
    </div>
    <template v-if="!chosen">
      <p v-if="!templates">{{ l('loading') }}</p>
      <p v-else-if="!templates.length">{{ l('noTemplates') }}</p>
      <ul v-else class="template-list">
        <li v-for="tpl in templates" :key="tpl.id">
          <button class="link" @click="pick(tpl)">{{ tpl.display || tpl.name }}</button>
          <p>{{ tpl.description }}</p>
          <small v-if="tpl.secrets?.length"
            >{{ l('needsSecrets') }} {{ tpl.secrets.join(', ') }}<template v-if="missingSecrets(tpl, secrets).length">
              · {{ $t('network.secretsMissing', missingSecrets(tpl, secrets).length) }}</template
            ></small
          >
        </li>
      </ul>
    </template>
    <template v-else>
      <p>{{ chosen.description }}</p>
      <ul v-if="chosen.notes?.length" class="notes">
        <li v-for="(n, i) in chosen.notes" :key="i">{{ n }}</li>
      </ul>
      <div class="fields">
        <label>{{ l('name') }}<input v-model.trim="form.name" :aria-invalid="!validName" /></label>
        <label>{{ l('displayName') }}<input v-model.trim="form.display" /></label>
      </div>
      <section v-if="chosen.secrets?.length" class="secrets">
        <h3>{{ l('secretsTitle') }}</h3>
        <p v-if="missing.length">{{ l('secretsMissingHint') }}</p>
        <p v-else>{{ l('secretsReady') }}</p>
        <div v-for="name in chosen.secrets" :key="name" class="bar">
          <code>{{ name }}</code>
          <span v-if="!missing.includes(name)" class="chip">{{ l('secretSet') }}</span>
          <template v-else>
            <input
              v-model="values[name]"
              type="password"
              autocomplete="off"
              :placeholder="l('secretValue')"
              :aria-label="name"
            />
            <Btn :disabled="!values[name] || busy" @click="saveSecret(name)">{{ l('saveSecret') }}</Btn>
          </template>
        </div>
      </section>
    </template>
    <p v-if="error" role="alert">{{ error }}</p>
    <div class="bar end">
      <Btn v-if="chosen" @click="chosen = null">{{ l('back') }}</Btn>
      <Btn @click="dialog.close()">{{ l('cancel') }}</Btn>
      <Btn v-if="chosen" color="primary" :disabled="!validName || busy" @click="create">{{ l('createBlueprint') }}</Btn>
    </div>
  </dialog>
</template>
