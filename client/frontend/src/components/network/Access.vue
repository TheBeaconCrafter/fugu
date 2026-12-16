<script setup>
import { inject, onMounted, ref } from 'vue'
import Btn from '@/components/ui/Btn.vue'
import { accessRequest, accessRow } from '@/utils/network'

const { net, run, plan, edit, l } = inject('network')
const view = ref()
onMounted(() =>
  run(async () => {
    const data = await net.getAccess()
    view.value = {
      ...data,
      entries: (Array.isArray(data) ? data : data.entries || []).map(accessRow)
    }
  })
)
function addGroup(row, select) {
  row.groups.push(select.value)
  select.value = ''
}
</script>
<template>
  <template v-if="view">
    <div v-if="view.proxies?.length || view.notes?.length" class="box access-info">
      <div v-for="p in view.proxies" :key="p.serverId">
        <div class="bar">
          <strong>{{ p.name }}</strong>
          <p>{{ p.software }} · {{ l(p.running ? 'running' : 'stoppedProxy') }}</p>
          <span v-if="p.guardDefault"
            >{{ l(p.guardDefault === 'BLOCK' ? 'blockDefault' : 'allowDefault') }} ({{ p.guardDefault }})</span
          >
        </div>
        <p v-if="p.serverId === view.luckpermsProxy">
          {{ [l('groupSource'), p.luckpermsSource || p.luckperms, p.luckpermsContext].filter(Boolean).join(' · ') }}
        </p>
        <p v-if="!p.running && /sql|maria|h2|mongo/i.test(p.luckperms)">
          {{ l('startProxy') }}
        </p>
        <p v-if="p.error">{{ p.error }}</p>
        <p v-for="note in p.notes" :key="note">{{ note }}</p>
      </div>
      <p v-for="note in view.notes" :key="note">{{ note }}</p>
    </div>
    <div v-if="view.entries.length" class="box access-list">
      <section v-for="r in view.entries" :key="r.name">
        <div>
          <h3>{{ r.name }}</h3>
          <p v-if="Object.keys(r.rules || {}).length">
            {{ l('differentRules') }}
          </p>
        </div>
        <select v-model="r.rule" :disabled="!edit" :aria-label="l('rule') + ' ' + r.name">
          <option value="open">{{ l('openMode') }}</option>
          <option value="permission">{{ l('permission') }}</option>
          <option value="default">{{ l('proxyDefault') }}</option>
        </select>
        <div>
          <template v-if="r.rule === 'permission'">
            <input
              v-model="r.override"
              :disabled="!edit"
              :aria-label="l('permission') + ' ' + r.name"
              :placeholder="r.permission || 'beaconlabs.server.' + r.name"
            />
            <template v-if="r.groupsKnown">
              <div class="bar grants">
                <span v-for="(g, i) in r.groups" :key="g" class="chip"
                  >{{ g }}
                  <button
                    v-if="edit"
                    class="link"
                    :aria-label="$t('network.removeGroup', { group: g })"
                    @click="r.groups.splice(i, 1)"
                  >
                    ×
                  </button>
                </span>
                <select
                  v-if="edit && view.luckpermsGroups?.length"
                  :aria-label="l('grantGroup') + ' ' + r.name"
                  @change="addGroup(r, $event.target)"
                >
                  <option value="" disabled selected>
                    {{ l('grantGroup') }}
                  </option>
                  <option v-for="g in view.luckpermsGroups.filter((g) => !r.groups.includes(g))" :key="g">
                    {{ g }}
                  </option>
                </select>
              </div>
              <p v-if="r.inheritedGroups?.length">
                <span v-for="g in r.inheritedGroups" :key="g" class="chip">{{ g }}</span>
                {{ l('inheritedHint') }}
              </p>
            </template>
            <p v-else>{{ l('unknownGroups') }}</p>
          </template>
        </div>
        <Btn v-if="edit" @click="plan('access-apply', accessRequest(r))">{{ l('review') }}</Btn>
      </section>
    </div>
    <p v-else>{{ l('noRules') }}</p>
  </template>
</template>
<style scoped>
.access-info,
section {
  overflow-wrap: anywhere;
}
section {
  display: grid;
  grid-template-columns: minmax(90px, 1fr) auto minmax(220px, 3fr) auto;
  align-items: start;
  gap: 12px;
}
section + section {
  border-top: 1px solid var(--border);
  padding-top: 12px;
}
.access-list section input:not([type='checkbox']) {
  width: 100%;
  box-sizing: border-box;
}
.access-list .grants {
  gap: 4px;
  margin: 6px 0;
}
.grants select {
  font-size: 13px;
  padding: 4px;
}
@media (max-width: 990px) {
  section {
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: center;
  }
  section > div:nth-child(3) {
    grid-column: 1/-1;
  }
  section > div:empty {
    display: none;
  }
}
</style>
