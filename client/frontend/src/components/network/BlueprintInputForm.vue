<script setup>
// One blueprint input in the editor (BlueprintInputsEditor.vue): every field
// of its type, the problem that blocks saving, and where it is used.
import { inject } from "vue";
import { useI18n } from "vue-i18n";
import Btn from "@/components/ui/Btn.vue";
import { INPUT_TYPES, parseOptions } from "@/utils/networkBlueprintInputs";

const draft = defineModel({ type: Object, required: true });
const optionsText = defineModel("options", { type: String, required: true });
defineProps({
  problem: { type: String, default: "" },
  usage: { type: String, default: "" },
  versionTargets: { type: Array, default: () => [] },
  adding: { type: Boolean, default: false },
});
defineEmits(["save", "cancel"]);
const { l } = inject("network");
const { t } = useI18n();
</script>
<template>
  <form class="nw-input-form" @submit.prevent="!problem && $emit('save')">
    <label class="nw-field">
      <span>{{ l("name") }}</span>
      <input
        v-model.trim="draft.name"
        spellcheck="false"
        placeholder="difficulty"
        :aria-invalid="problem === 'name' || problem === 'unique'"
      />
    </label>
    <label class="nw-field">
      <span>{{ l("label") }}</span>
      <input v-model="draft.label" :placeholder="draft.name" />
    </label>
    <label class="nw-field">
      <span>{{ l("type") }}</span>
      <select v-model="draft.type">
        <option v-for="ty in INPUT_TYPES" :key="ty" :value="ty">
          {{ l("inputType." + ty) }}
        </option>
      </select>
    </label>
    <label class="nw-field">
      <span>{{ l("default") }}</span>
      <select v-if="draft.type === 'bool'" v-model="draft.default">
        <option :value="true">{{ l("on") }}</option>
        <option :value="false">{{ l("off") }}</option>
      </select>
      <select v-else-if="draft.type === 'select'" v-model="draft.default">
        <option value="">{{ l("firstOption") }}</option>
        <option v-for="o in parseOptions(optionsText)" :key="o" :value="o">
          {{ o }}
        </option>
      </select>
      <input
        v-else
        v-model="draft.default"
        :type="draft.type === 'number' ? 'number' : 'text'"
        :placeholder="draft.type === 'version' ? 'latest' : ''"
        spellcheck="false"
        :aria-invalid="problem === 'default'"
      />
    </label>
    <label v-if="draft.type === 'select'" class="nw-field nw-input-wide">
      <span>{{ l("options") }}</span>
      <textarea
        v-model="optionsText"
        rows="3"
        spellcheck="false"
        placeholder="peaceful&#10;easy&#10;normal&#10;hard"
        :aria-invalid="problem === 'options'"
      />
    </label>
    <template v-if="draft.type === 'number'">
      <label class="nw-field">
        <span>{{ l("min") }}</span>
        <input
          v-model="draft.min"
          type="number"
          :aria-invalid="problem === 'range'"
        />
      </label>
      <label class="nw-field">
        <span>{{ l("max") }}</span>
        <input
          v-model="draft.max"
          type="number"
          :aria-invalid="problem === 'range'"
        />
      </label>
    </template>
    <label v-if="draft.type === 'version'" class="nw-field nw-input-wide">
      <span>{{ l("versionOf") }}</span>
      <select v-model="draft.versionOf">
        <option value="">{{ l("versionOfNone") }}</option>
        <option v-for="v in versionTargets" :key="v.value" :value="v.value">
          {{ v.label }}
        </option>
        <option
          v-if="
            draft.versionOf &&
            !versionTargets.some((v) => v.value === draft.versionOf)
          "
          :value="draft.versionOf"
        >
          {{ draft.versionOf }}
        </option>
      </select>
    </label>
    <label class="nw-field nw-input-wide">
      <span>{{ l("description") }}</span>
      <input v-model="draft.description" />
    </label>
    <label class="nw-input-check">
      <input v-model="draft.required" type="checkbox" />
      {{ l("requiredInput") }}
    </label>
    <div class="nw-input-actions">
      <small class="nw-meta" :class="{ 'nw-invalid': problem }">{{
        problem && (draft.name || problem !== "name")
          ? l("inputProblem." + problem)
          : t("network.inputUsage", { usage })
      }}</small>
      <span class="nw-spacer" />
      <button type="button" class="nw-link quiet" @click="$emit('cancel')">
        {{ l("cancel") }}
      </button>
      <Btn type="submit" class="sm" :disabled="!!problem">{{
        adding ? l("addInput") : l("done")
      }}</Btn>
    </div>
  </form>
</template>
<style scoped lang="scss">
.nw-input-form {
  grid-column: 1 / -1;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  padding: 12px 16px 14px;
  background: var(--surface-inset);
  border-top: 1px solid var(--border);
}
.nw-input-wide {
  grid-column: span 2;
}
.nw-input-form textarea {
  font: inherit;
  resize: vertical;
}
.nw-input-check {
  grid-column: 1 / -1;
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-sm);
  color: var(--fg);
}
.nw-input-actions {
  grid-column: 1 / -1;
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}
.nw-invalid {
  color: var(--error);
}
@media (max-width: 760px) {
  .nw-input-form {
    grid-template-columns: 1fr 1fr;
  }
  .nw-input-wide {
    grid-column: 1 / -1;
  }
}
</style>
