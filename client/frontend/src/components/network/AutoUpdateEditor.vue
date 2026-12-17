<script setup>
// spec.autoUpdate and plugins[].autoUpdate of the blueprint being edited;
// reads and writes the spec JSON the editor below shows
import { computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import { effectiveVersion, parseSpec, pluginAutoUpdate, versionInput, pluginLabel, setPluginAutoUpdate, setSpecAutoUpdate } from '@/utils/networkAutoUpdate'
const text = defineModel({ type: String, required: true })
const { l, edit } = inject('network')
const { t } = useI18n()
const spec = computed(() => parseSpec(text.value))
const plugins = computed(() => (spec.value?.plugins || []).map((p) => ({ plugin: p, ...pluginAutoUpdate(spec.value, p) })))
function change(fn) {
  const next = parseSpec(text.value)
  if (next && fn(next) !== false) text.value = JSON.stringify(next, null, 2)
}
const reason = (p) => {
  const input = versionInput(spec.value, p.plugin)
  return t('network.autoUpdateReason.' + p.reason, {
    version: input ? effectiveVersion(spec.value, p.plugin) : p.plugin.version,
    input: input?.label || input?.name || ''
  })
}
</script>
<template>
  <section class="autoupdate-editor">
    <h3>{{ l('pluginAutoUpdate') }}</h3>
    <p v-if="!spec">{{ l('autoUpdateFixJson') }}</p>
    <template v-else>
      <fieldset :disabled="!edit" class="checks">
        <label
          ><input
            type="checkbox"
            :checked="!!spec.autoUpdate?.enabled"
            @change="change((s) => setSpecAutoUpdate(s, 'enabled', $event.target.checked))"
          />{{ l('autoUpdateEnabled') }}</label
        >
        <label
          ><input
            type="checkbox"
            :checked="!!spec.autoUpdate?.plugins"
            @change="change((s) => setSpecAutoUpdate(s, 'plugins', $event.target.checked))"
          />{{ l('autoUpdateDefault') }}</label
        >
      </fieldset>
      <p v-if="!spec.autoUpdate?.enabled">{{ l('autoUpdateOffHint') }}</p>
      <ul v-if="plugins.length" class="plugin-rows" :class="{ off: !spec.autoUpdate?.enabled }">
        <li v-for="(p, i) in plugins" :key="i">
          <label
            ><input
              type="checkbox"
              :checked="p.tracked"
              :disabled="!edit || p.locked"
              @change="change((s) => setPluginAutoUpdate(s, i, $event.target.checked))"
            /><span class="truncate" :title="pluginLabel(p.plugin)">{{ pluginLabel(p.plugin) }}</span></label
          >
          <small>{{ p.plugin.source }}</small>
          <small v-if="p.reason" class="reason">{{ reason(p) }}</small>
          <small v-else-if="p.explicit">{{ l('autoUpdateOwn') }}</small>
        </li>
      </ul>
      <p v-else>{{ l('autoUpdateNoPlugins') }}</p>
    </template>
  </section>
</template>
