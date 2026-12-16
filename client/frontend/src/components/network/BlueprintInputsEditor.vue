<script setup>
// spec.inputs of the blueprint being edited: what Create server asks for.
// A compact list; one input opens inline to edit. Reads and writes the spec
// JSON that Advanced shows.
import { computed, inject, ref } from "vue";
import { useI18n } from "vue-i18n";
import BlueprintInputForm from "./BlueprintInputForm.vue";
import Icon from "@/components/ui/Icon.vue";
import { parseSpec } from "@/utils/networkAutoUpdate";
import {
  cleanInput,
  editableInput,
  inputProblem,
  newInput,
  parseOptions,
} from "@/utils/networkBlueprintInputs";

const text = defineModel({ type: String, required: true });
const { l, edit } = inject("network");
const { t } = useI18n();
const spec = computed(() => parseSpec(text.value));
const inputs = computed(() => spec.value?.inputs || []);

// versionOf choices: the blueprint's software and its catalog plugins
const versionTargets = computed(() => [
  {
    value: "software",
    label: t("network.versionOfSoftware", {
      software: spec.value?.software?.type || l("software"),
    }),
  },
  ...(spec.value?.plugins || [])
    .filter((p) => ["modrinth", "hangar", "github"].includes(p.source) && p.id)
    .map((p) => ({
      value: `plugin:${p.source}:${p.id}`,
      label: p.name || p.id,
    })),
]);

const editing = ref(-1), // index, inputs.length for a new one
  draft = ref(null),
  optionsText = ref("");
function open(i) {
  editing.value = i;
  draft.value = editableInput(
    i < inputs.value.length ? inputs.value[i] : newInput(),
  );
  optionsText.value = draft.value.options.join("\n");
}
const cleaned = computed(
  () =>
    draft.value &&
    cleanInput({ ...draft.value, options: parseOptions(optionsText.value) }),
);
const problem = computed(
  () =>
    cleaned.value &&
    inputProblem(
      cleaned.value,
      inputs.value.filter((_, i) => i !== editing.value),
    ),
);
function change(fn) {
  const next = parseSpec(text.value);
  if (next && fn(next) !== false) text.value = JSON.stringify(next, null, 2);
}
function save() {
  if (problem.value) return;
  const value = cleaned.value,
    at = editing.value;
  change((s) => {
    s.inputs ??= [];
    if (at < s.inputs.length) s.inputs[at] = value;
    else s.inputs.push(value);
  });
  editing.value = -1;
  draft.value = null;
}
function remove(i) {
  change((s) => {
    s.inputs.splice(i, 1);
    if (!s.inputs.length) delete s.inputs;
  });
  if (editing.value === i) editing.value = -1;
}
const defaultText = (i) =>
  i.default == null
    ? ""
    : i.type === "bool"
      ? l(i.default ? "on" : "off")
      : String(i.default);
const usage = (i) => `{{ .Inputs.${i.name} }}`;
</script>
<template>
  <section class="nw-panel nw-bp-inputs" data-shot="inputs-editor">
    <header class="nw-panel-head">
      <h2>{{ l("inputs") }}</h2>
      <span class="nw-meta nw-bp-inputs-hint">{{ l("inputsHint") }}</span>
      <span class="nw-spacer" />
      <button
        v-if="edit && spec && editing < 0"
        type="button"
        class="nw-link"
        @click="open(inputs.length)"
      >
        + {{ l("addInput") }}
      </button>
    </header>
    <p v-if="!spec" class="nw-panel-body nw-meta">
      {{ l("autoUpdateFixJson") }}
    </p>
    <template v-else>
      <ul v-if="inputs.length" class="nw-rows nw-input-rows">
        <li
          v-for="(i, n) in inputs"
          :key="i.name + n"
          :class="{ open: editing === n }"
        >
          <button
            type="button"
            class="nw-input-row"
            :disabled="!edit"
            @click="editing === n ? (editing = -1) : open(n)"
          >
            <span class="nw-row-main">
              <span class="nw-row-title">
                <span class="nw-ellipsis">{{ i.label || i.name }}</span>
                <span v-if="i.required" class="nw-badge">{{
                  l("required")
                }}</span>
              </span>
              <span class="nw-meta nw-ellipsis">
                <code>{{ i.name }}</code> · {{ l("inputType." + i.type)
                }}<template v-if="i.type === 'select'">
                  · {{ i.options?.join(", ") }}</template
                ><template
                  v-if="i.type === 'number' && (i.min != null || i.max != null)"
                >
                  · {{ i.min ?? "…" }}–{{ i.max ?? "…" }}</template
                >
              </span>
            </span>
            <span class="nw-input-default nw-meta nw-ellipsis">{{
              defaultText(i)
            }}</span>
          </button>
          <button
            v-if="edit"
            type="button"
            class="nw-link quiet nw-input-remove"
            :aria-label="t('network.removeInput', { name: i.name })"
            @click="remove(n)"
          >
            <Icon name="close" />
          </button>
          <BlueprintInputForm
            v-if="editing === n && draft"
            v-model="draft"
            v-model:options="optionsText"
            :problem="problem"
            :usage="usage(cleaned)"
            :version-targets="versionTargets"
            @save="save"
            @cancel="editing = -1"
          />
        </li>
        <li v-if="editing === inputs.length" class="open nw-input-new">
          <BlueprintInputForm
            v-if="editing === inputs.length && draft"
            v-model="draft"
            v-model:options="optionsText"
            :problem="problem"
            :usage="usage(cleaned)"
            :version-targets="versionTargets"
            :adding="true"
            @save="save"
            @cancel="editing = -1"
          />
        </li>
      </ul>
      <template v-else>
        <p v-if="editing < 0" class="nw-panel-body nw-meta">
          {{ l("noInputs") }}
        </p>
        <div v-else class="nw-input-first">
          <BlueprintInputForm
            v-if="editing === inputs.length && draft"
            v-model="draft"
            v-model:options="optionsText"
            :problem="problem"
            :usage="usage(cleaned)"
            :version-targets="versionTargets"
            :adding="true"
            @save="save"
            @cancel="editing = -1"
          />
        </div>
      </template>
    </template>
  </section>
</template>
<style scoped lang="scss">
.nw-bp-inputs-hint {
  min-width: 0;
}
.nw-input-rows > li {
  display: grid !important;
  grid-template-columns: minmax(0, 1fr) auto;
  padding: 0 !important;
  align-items: center;
}
.nw-input-row {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
  padding: 9px 8px 9px 16px;
  border: 0;
  background: none;
  font: inherit;
  color: inherit;
  text-align: left;
  cursor: pointer;
}
.nw-input-row:hover:not(:disabled) {
  background: var(--surface-hover);
}
.nw-input-row:disabled {
  cursor: default;
}
.nw-input-row .nw-row-title {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.nw-input-row code {
  font-size: var(--text-xs);
}
.nw-input-default {
  flex: none;
  max-width: 30%;
  font-variant-numeric: tabular-nums;
}
.nw-input-remove {
  padding: 8px 18px 8px 12px;
  display: grid;
  place-items: center;
}
.nw-input-new :deep(.nw-input-form) {
  border-top: 0;
}
@media (max-width: 760px) {
  .nw-bp-inputs-hint {
    display: none;
  }
  .nw-input-default {
    display: none;
  }
}
</style>
