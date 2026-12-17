<script setup>
// The network at a glance: proxies with their servers, the software in use and
// what needs attention. Drift is summarised per software; the detail lives on
// the Software and Plugins screens.
import { computed, inject, onUnmounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import SoftwareIcon from "./SoftwareIcon.vue";
import ServerMenu from "./ServerMenu.vue";
import MemberDrawer from "./MemberDrawer.vue";
import TemporaryMenu from "./TemporaryMenu.vue";
import {
  attention,
  firstLine,
  isTemporary,
  versionSpread,
} from "@/utils/networkView";
import { soonest } from "@/utils/networkTemporary";

const { overview, excluded, rows, l } = inject("network");
const { t } = useI18n();
const member = ref();
const members = computed(() => new Map(rows.value.map((r) => [r.serverId, r])));
const backends = computed(() => rows.value.filter((r) => r.role !== "proxy"));
const running = computed(() => rows.value.filter((r) => r.running).length);
const spread = computed(() => versionSpread(backends.value));
const issues = computed(() => attention(overview.value.warnings));
const now = ref(Date.now());
const clock = setInterval(() => (now.value = Date.now()), 30000);
onUnmounted(() => clearInterval(clock));
const temporary = computed(() =>
  soonest(rows.value.filter(isTemporary), now.value),
);
const notOnProxy = computed(() =>
  backends.value.filter((r) => !r.onProxies?.length),
);
const quiet = computed(
  () =>
    !issues.value.errors.length &&
    !issues.value.other.length &&
    !issues.value.pluginDrift.length &&
    !notOnProxy.value.length &&
    !temporary.value.length,
);

function proxyStats(p) {
  const list = (p.servers || []).filter((e) => e.serverId && !e.excluded);
  return {
    servers: list.length,
    running: list.filter((e) => members.value.get(e.serverId)?.running).length,
    external: (p.servers || []).filter((e) => !e.serverId).length,
    max: members.value.get(p.serverId)?.maxPlayers,
  };
}
// one open state for every proxy card, so the side-by-side cards stay level
const serversOpen = ref(false);
const memberFocus = ref("");
const open = (id, focus = "") => {
  memberFocus.value = focus;
  member.value = members.value.get(id);
};
</script>
<template>
  <div class="nw-overview">
    <p class="nw-totals">
      <span>{{ t("network.serverCount", backends.length) }}</span>
      <span>{{ t("network.runningCount", running) }}</span>
      <span>{{ t("network.proxyCount", overview.proxies?.length || 0) }}</span>
      <router-link
        v-if="excluded.length"
        class="nw-link quiet"
        :to="{ path: '/network/servers', hash: '#excluded' }"
        >{{ t("network.excludedCount", excluded.length) }}</router-link
      >
      <span class="nw-spacer" />
      <router-link class="nw-link" to="/network/servers">{{
        l("viewServers")
      }}</router-link>
    </p>

    <section class="nw-proxies" :aria-label="l('proxies')">
      <p v-if="!overview.proxies?.length" class="nw-panel nw-empty">
        {{ l("noProxies") }}
      </p>
      <article
        v-for="p in overview.proxies"
        :key="p.serverId"
        class="nw-panel nw-proxy"
      >
        <header class="nw-proxy-head">
          <SoftwareIcon
            :software="p.software"
            :version="p.version"
            :size="22"
          />
          <div class="nw-row-main">
            <h2 class="nw-row-title">
              <span
                class="nw-dot"
                :class="{ up: p.running, error: !!p.error }"
              />
              <span :title="p.name">{{ p.name }}</span>
            </h2>
            <span class="nw-meta nw-ellipsis">{{
              [p.software + " " + (p.version || ""), p.publicHostname]
                .filter(Boolean)
                .join(" · ")
            }}</span>
          </div>
          <ServerMenu :server="p" @open="(s, f) => open(s.serverId, f)" />
        </header>
        <dl class="nw-stats">
          <div>
            <dt>{{ l("players") }}</dt>
            <dd>
              {{ p.players ?? "—"
              }}<small v-if="proxyStats(p).max">
                / {{ proxyStats(p).max }}</small
              >
            </dd>
          </div>
          <div>
            <dt>{{ l("servers") }}</dt>
            <dd>
              {{ proxyStats(p).servers
              }}<small>
                · {{ t("network.runningCount", proxyStats(p).running) }}</small
              >
            </dd>
          </div>
          <div v-if="p.beaconlabs">
            <dt>BeaconLabs</dt>
            <dd>{{ p.beaconlabs.version }}</dd>
          </div>
        </dl>
        <p v-if="p.error" class="nw-proxy-error" :title="p.error">
          {{ firstLine(p.error) }}
        </p>
        <details
          v-if="p.servers?.length"
          class="nw-disclosure"
          :open="serversOpen"
          @toggle="serversOpen = $event.target.open"
        >
          <summary>{{ l("showServers") }}</summary>
          <ul class="nw-proxy-servers">
            <li v-for="e in p.servers" :key="e.name">
              <button
                v-if="members.has(e.serverId) && !e.excluded"
                type="button"
                @click="open(e.serverId)"
              >
                <span
                  class="nw-dot"
                  :class="{ up: members.get(e.serverId)?.running }"
                />
                <span class="nw-ellipsis">{{
                  members.get(e.serverId).name
                }}</span>
                <span class="nw-meta">{{ e.name }}</span>
              </button>
              <span v-else class="nw-external" :title="e.address">
                <span class="nw-ellipsis">{{ e.name }}</span>
                <span class="nw-meta">{{
                  e.excluded ? l("excludedTag") : l("external")
                }}</span>
              </span>
            </li>
          </ul>
        </details>
      </article>
    </section>

    <div class="nw-overview-grid">
      <section class="nw-panel">
        <header class="nw-panel-head">
          <h2>{{ l("attention") }}</h2>
        </header>
        <p v-if="quiet" class="nw-empty">{{ l("allClear") }}</p>
        <ul v-else class="nw-rows">
          <li v-for="(w, i) in issues.errors" :key="'e' + i" class="nw-issue">
            <span class="nw-dot error" />
            <details class="nw-issue-detail">
              <summary>
                <span class="nw-issue-text">{{ firstLine(w.message) }}</span>
                <span class="nw-meta">{{ l("details") }}</span>
              </summary>
              <p>{{ w.message }}</p>
            </details>
          </li>
          <li v-if="notOnProxy.length" class="nw-issue">
            <span class="nw-dot warn" />
            <span class="nw-issue-text">{{
              t("network.notOnProxy", notOnProxy.length)
            }}</span>
            <router-link
              class="nw-link"
              :to="{ path: '/network/servers', query: { proxy: 'none' } }"
              >{{ l("show") }}</router-link
            >
          </li>
          <li
            v-for="(w, i) in issues.other.filter(
              (w) =>
                w.kind !== 'not-on-proxy' && !w.kind?.startsWith('temporary'),
            )"
            :key="'o' + i"
            class="nw-issue"
          >
            <span class="nw-dot warn" />
            <span class="nw-issue-text" :title="w.message">{{
              w.message
            }}</span>
          </li>
          <li v-if="issues.pluginDrift.length" class="nw-issue">
            <span class="nw-dot" />
            <span class="nw-issue-text">{{
              t("network.pluginDriftCount", issues.pluginDrift.length)
            }}</span>
            <router-link
              class="nw-link"
              :to="{ path: '/network/plugins', query: { show: 'drift' } }"
              >{{ l("view") }}</router-link
            >
          </li>
          <li
            v-if="temporary.length"
            class="nw-issue nw-issue-temp"
            data-shot="overview-temporary"
          >
            <div class="nw-issue-head">
              <span class="nw-dot" />
              <span class="nw-issue-text">{{
                t("network.temporaryCount", temporary.length)
              }}</span>
              <router-link
                class="nw-link"
                :to="{ path: '/network/servers', query: { temporary: '1' } }"
                >{{
                  temporary.length > 3
                    ? t("network.showAllN", temporary.length)
                    : l("show")
                }}</router-link
              >
            </div>
            <ul class="nw-temp-list">
              <li v-for="r in temporary.slice(0, 3)" :key="r.serverId">
                <button
                  type="button"
                  class="nw-link quiet nw-ellipsis"
                  @click="open(r.serverId)"
                >
                  {{ r.name }}
                </button>
                <TemporaryMenu :member="r" :now="now" />
              </li>
            </ul>
          </li>
        </ul>
      </section>

      <section class="nw-panel">
        <header class="nw-panel-head">
          <h2>{{ l("softwareInUse") }}</h2>
          <span class="nw-spacer" />
          <router-link
            v-if="spread.some((s) => s.drift)"
            class="nw-link"
            to="/network/software"
            >{{ l("upgradeServers") }}</router-link
          >
        </header>
        <ul class="nw-rows">
          <li v-for="s in spread" :key="s.software" class="nw-software">
            <details class="nw-software-detail">
              <summary>
                <SoftwareIcon :software="s.software" :size="18" />
                <span class="nw-software-name">{{ s.software }}</span>
                <span class="nw-meta">{{
                  t("network.serverCount", s.total)
                }}</span>
                <span class="nw-spacer" />
                <span v-if="s.drift" class="nw-badge warn">{{
                  t("network.versionCount", s.versions.length)
                }}</span>
                <span v-else class="nw-meta">{{
                  s.versions[0]?.version || "—"
                }}</span>
              </summary>
              <ul class="nw-version-list">
                <li v-for="v in s.versions" :key="v.version">
                  <span class="nw-version">{{
                    v.version || l("unknown")
                  }}</span>
                  <span class="nw-version-servers">
                    <button
                      v-for="r in backends.filter(
                        (r) =>
                          r.software === s.software &&
                          (r.version || '') === v.version,
                      )"
                      :key="r.serverId"
                      type="button"
                      class="nw-badge"
                      @click="open(r.serverId)"
                    >
                      {{ r.name }}
                    </button>
                  </span>
                </li>
              </ul>
            </details>
          </li>
        </ul>
      </section>
    </div>
  </div>
  <MemberDrawer v-if="member" :member="member" :focus="memberFocus" @close="member = null" />
</template>
<style scoped lang="scss">
.nw-overview {
  display: flex;
  flex-direction: column;
  gap: 16px;
}
.nw-totals {
  display: flex;
  align-items: center;
  gap: 16px;
  flex-wrap: wrap;
  color: var(--fg-muted);
  font-variant-numeric: tabular-nums;
}
.nw-proxies {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(340px, 100%), 1fr));
  gap: 12px;
}
.nw-proxy-head {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px 16px 0;
}
.nw-proxy-head h2 {
  font-size: var(--text-md);
  font-weight: var(--weight-semibold);
  margin: 0;
}
.nw-stats {
  display: flex;
  gap: 28px;
  margin: 0;
  padding: 12px 16px 14px 50px;
  flex-wrap: wrap;
}
.nw-stats div {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.nw-stats dt {
  font-size: var(--text-xs);
  color: var(--fg-subtle);
}
.nw-stats dd {
  margin: 0;
  font-size: var(--text-md);
  font-weight: var(--weight-semibold);
  color: var(--fg);
  font-variant-numeric: tabular-nums;
}
.nw-stats small {
  font-size: var(--text-sm);
  font-weight: var(--weight-regular);
  color: var(--fg-subtle);
}
.nw-proxy-error {
  margin: 0 16px 12px 50px;
  color: var(--error);
  font-size: var(--text-sm);
}
.nw-proxy details {
  border-top: 1px solid var(--border);
}
.nw-proxy details > summary {
  padding: 10px 16px;
  font-size: var(--text-sm);
}
.nw-proxy-servers {
  list-style: none;
  margin: 0;
  padding: 0 8px 10px;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(200px, 100%), 1fr));
  column-gap: 8px;
}
.nw-proxy-servers button,
.nw-external {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-width: 0;
  padding: 6px 8px;
  border: 0;
  border-radius: var(--radius-sm);
  background: none;
  color: var(--fg);
  font: inherit;
  font-size: var(--text-sm);
  text-align: left;
  cursor: pointer;
  box-sizing: border-box;
}
.nw-external {
  cursor: default;
  color: var(--fg-muted);
}
.nw-proxy-servers button:hover {
  background: var(--surface-hover);
}
.nw-proxy-servers .nw-meta {
  margin-left: auto;
  flex: none;
}
.nw-overview-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(420px, 100%), 1fr));
  gap: 12px;
  align-items: start;
}
.nw-issue {
  align-items: flex-start !important;
}
.nw-issue > .nw-dot {
  margin-top: 6px;
}
.nw-issue-text {
  flex: 1;
  min-width: 0;
  color: var(--fg);
}
.nw-issue-temp {
  flex-direction: column;
  align-items: stretch !important;
  gap: 6px !important;
}
.nw-issue-head {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}
.nw-temp-list {
  list-style: none;
  margin: 0;
  padding: 0 0 0 20px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.nw-temp-list li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-width: 0;
  font-size: var(--text-sm);
}
.nw-temp-list .nw-link {
  min-width: 0;
  text-align: left;
}
.nw-issue-detail {
  flex: 1;
  min-width: 0;
}
.nw-issue-detail summary {
  display: flex;
  gap: 10px;
  list-style: none;
  cursor: pointer;
  font-weight: inherit;
}
.nw-issue-detail summary::-webkit-details-marker {
  display: none;
}
.nw-issue-detail[open] .nw-meta {
  display: none;
}
.nw-issue-detail p {
  margin-top: 8px;
  font-size: var(--text-sm);
  overflow-wrap: anywhere;
}
.nw-software {
  display: block !important;
  padding: 0 !important;
}
.nw-software-detail > summary {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 16px;
  min-height: 44px;
  box-sizing: border-box;
  list-style: none;
  cursor: pointer;
  font-weight: inherit;
}
.nw-software-detail > summary::-webkit-details-marker {
  display: none;
}
.nw-software-detail > summary:hover {
  background: var(--surface-hover);
}
.nw-software-name {
  color: var(--fg);
  font-weight: var(--weight-medium);
  text-transform: capitalize;
}
.nw-version-list {
  list-style: none;
  margin: 0;
  padding: 2px 16px 12px 44px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.nw-version-list li {
  display: flex;
  gap: 12px;
  align-items: baseline;
}
.nw-version {
  flex: none;
  width: 72px;
  color: var(--fg);
  font-variant-numeric: tabular-nums;
}
.nw-version-servers {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  min-width: 0;
}
@media (max-width: 600px) {
  .nw-stats {
    padding-left: 16px;
    gap: 20px;
  }
  .nw-proxy-error {
    margin-left: 16px;
  }
  .nw-version-list {
    padding-left: 16px;
  }
}
</style>
