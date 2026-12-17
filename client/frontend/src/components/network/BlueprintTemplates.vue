<script setup>
// "New from template": built-in blueprint templates (GET/POST /blueprint-templates)
import { computed, inject, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { missingSecrets, pluginAutoUpdate } from '@/utils/networkAutoUpdate'
import { inputDefault } from '@/utils/networkBlueprintInputs'
import { sourceLabel } from '@/utils/networkPluginUpdates'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import SoftwareIcon from './SoftwareIcon.vue'
const emit = defineEmits(['created'])
const { net, run, l, busy } = inject('network')
const { t } = useI18n()
// what a template brings: its inputs and its plugins with their sources
const inputsOf = (tpl) => tpl?.spec?.inputs || []
const pluginsOf = (tpl) => tpl?.spec?.plugins || []
const defaultText = (i) => {
  const d = inputDefault(i)
  return i.type === 'bool' ? l(d ? 'on' : 'off') : String(d)
}
const pluginText = (p) =>
  p.source === 'auto' ? l('sourceRegistry') : [sourceLabel(p.source), p.id || p.file || p.url].filter(Boolean).join(' · ')
const pluginName = (p) => p.name || (p.id || '').split('/').pop() || p.file || p.source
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
  <dialog ref="dialog" class="nw-sheet nw-templates" data-shot="templates">
    <header>
      <div class="nw-tpl-title">
        <button v-if="chosen" type="button" class="nw-link quiet nw-tpl-back" @click="chosen = null"><Icon name="chevron-left" />{{ l('newFromTemplate') }}</button>
        <h2>{{ chosen ? chosen.display || chosen.name : l('newFromTemplate') }}</h2>
      </div>
      <button type="button" class="nw-close" :aria-label="l('close')" @click="dialog.close()"><Icon name="close" /></button>
    </header>
    <div class="nw-sheet-body">
      <template v-if="!chosen">
        <p v-if="!templates" class="nw-meta">{{ l('loading') }}</p>
        <p v-else-if="!templates.length" class="nw-meta">{{ l('noTemplates') }}</p>
        <ul v-else class="nw-tpl-list">
          <li v-for="tpl in templates" :key="tpl.id">
            <button type="button" class="nw-tpl-row" data-shot="template" @click="pick(tpl)">
              <SoftwareIcon :software="tpl.spec?.software?.type" :size="22" />
              <span class="nw-tpl-main">
                <span class="nw-tpl-name">{{ tpl.display || tpl.name }}</span>
                <span class="nw-meta">{{ tpl.description }}</span>
                <span class="nw-meta nw-tpl-facts">
                  <span v-if="inputsOf(tpl).length">{{ t('network.inputCount', inputsOf(tpl).length) }}</span>
                  <span v-if="pluginsOf(tpl).length">{{ t('network.pluginCount', pluginsOf(tpl).length) }}</span>
                  <span v-if="missingSecrets(tpl, secrets).length" class="nw-tpl-warn">{{ t('network.secretsMissing', missingSecrets(tpl, secrets).length) }}</span>
                </span>
              </span>
              <Icon name="chevron-right" />
            </button>
          </li>
        </ul>
      </template>
      <template v-else>
        <p class="nw-tpl-desc">{{ chosen.description }}</p>
        <div class="nw-form-grid">
          <label class="nw-field">
            <span>{{ l('name') }}</span>
            <input v-model.trim="form.name" spellcheck="false" :aria-invalid="!validName" />
          </label>
          <label class="nw-field">
            <span>{{ l('displayName') }}</span>
            <input v-model.trim="form.display" />
          </label>
        </div>

        <section v-if="inputsOf(chosen).length">
          <h3 class="nw-section-title">{{ l('templateAsks') }}</h3>
          <ul class="nw-tpl-table">
            <li v-for="i in inputsOf(chosen)" :key="i.name">
              <span class="nw-ellipsis">{{ i.label || i.name }}</span>
              <span class="nw-meta nw-ellipsis">{{ i.type === 'select' ? i.options?.join(' / ') : l('inputType.' + i.type) }}<template v-if="i.type === 'number' && (i.min != null || i.max != null)"> · {{ i.min }}–{{ i.max }}</template></span>
              <span class="nw-tpl-default">{{ defaultText(i) }}</span>
            </li>
          </ul>
        </section>

        <section v-if="pluginsOf(chosen).length">
          <h3 class="nw-section-title">{{ l('plugins') }}</h3>
          <ul class="nw-tpl-table">
            <li v-for="(p, n) in pluginsOf(chosen)" :key="n">
              <span class="nw-ellipsis">{{ pluginName(p) }}</span>
              <span class="nw-meta nw-ellipsis" :title="p.asset">{{ pluginText(p) }}<template v-if="p.asset"> · {{ p.asset }}</template></span>
              <span v-if="chosen.spec?.autoUpdate?.enabled && pluginAutoUpdate(chosen.spec, p).tracked" class="nw-badge ok">{{ l('autoUpdateShort') }}</span>
              <span v-else />
            </li>
          </ul>
        </section>

        <ul v-if="chosen.notes?.length" class="nw-tpl-notes">
          <li v-for="(n, i) in chosen.notes" :key="i" class="nw-meta">{{ n }}</li>
        </ul>

        <section v-if="chosen.secrets?.length" class="nw-tpl-secrets">
          <h3 class="nw-section-title">{{ l('secretsTitle') }}</h3>
          <p class="nw-meta">{{ missing.length ? l('secretsMissingHint') : l('secretsReady') }}</p>
          <div v-for="name in chosen.secrets" :key="name" class="nw-tpl-secret">
            <code>{{ name }}</code>
            <span v-if="!missing.includes(name)" class="nw-badge ok">{{ l('secretSet') }}</span>
            <template v-else>
              <input v-model="values[name]" type="password" autocomplete="off" :placeholder="l('secretValue')" :aria-label="name" />
              <Btn class="sm" :disabled="!values[name] || busy" @click="saveSecret(name)">{{ l('saveSecret') }}</Btn>
            </template>
          </div>
        </section>
      </template>
      <p v-if="error" class="nw-tpl-error" role="alert">{{ error }}</p>
    </div>
    <footer v-if="chosen">
      <span class="nw-spacer" />
      <Btn @click="dialog.close()">{{ l('cancel') }}</Btn>
      <Btn color="primary" :disabled="!validName || busy" @click="create">{{ l('createBlueprint') }}</Btn>
    </footer>
  </dialog>
</template>
<style scoped lang="scss">
.nw-tpl-title {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.nw-tpl-back {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  font-size: var(--text-sm);
}
.nw-tpl-list,
.nw-tpl-table,
.nw-tpl-notes {
  list-style: none;
  margin: 0;
  padding: 0;
}
.nw-tpl-list li + li {
  border-top: 1px solid var(--border);
}
.nw-tpl-row {
  display: flex;
  align-items: center;
  gap: 14px;
  width: 100%;
  padding: 12px 4px;
  border: 0;
  background: none;
  font: inherit;
  color: inherit;
  text-align: left;
  cursor: pointer;
  border-radius: var(--radius-sm);
}
.nw-tpl-row:hover {
  background: var(--surface-hover);
}
.nw-tpl-row > :deep(.icon) {
  color: var(--fg-subtle);
}
.nw-tpl-main {
  display: flex;
  flex-direction: column;
  gap: 3px;
  flex: 1;
  min-width: 0;
}
.nw-tpl-name {
  color: var(--fg);
  font-weight: var(--weight-medium);
}
.nw-tpl-facts {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
}
.nw-tpl-warn {
  color: var(--warning);
}
.nw-tpl-desc {
  margin: 0;
  color: var(--fg-muted);
}
.nw-tpl-table {
  margin-top: 6px;
}
.nw-tpl-table li {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.4fr) auto;
  gap: 12px;
  align-items: center;
  min-height: 32px;
  font-size: var(--text-sm);
  color: var(--fg);
}
.nw-tpl-table li + li {
  border-top: 1px solid var(--border);
}
.nw-tpl-default {
  font-variant-numeric: tabular-nums;
  color: var(--fg);
  text-align: right;
}
.nw-tpl-notes {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.nw-tpl-secret {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 8px;
  flex-wrap: wrap;
}
.nw-tpl-secret input {
  flex: 1;
  min-width: 140px;
  height: var(--control-height-sm);
}
.nw-tpl-error {
  color: var(--error);
  margin: 0;
}
@media (max-width: 600px) {
  .nw-tpl-table li {
    grid-template-columns: minmax(0, 1fr) auto;
    padding: 4px 0;
  }
  .nw-tpl-table li > :nth-child(2) {
    grid-column: 1;
    grid-row: 2;
  }
  .nw-tpl-table li > :nth-child(3) {
    grid-column: 2;
    grid-row: 1 / span 2;
  }
}
</style>
