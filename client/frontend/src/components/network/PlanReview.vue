<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { guessedAddress, splitPlan, uniformPlan, transition, changeIcon, isRollbackCopy, sentence, diff } from '@/utils/network'
import Icon from '@/components/ui/Icon.vue'
import Btn from '@/components/ui/Btn.vue'
import SoftwareIcon from './SoftwareIcon.vue'
const props = defineProps({ review: { type: Object, required: true } })
defineEmits(['confirm', 'close'])
const { l, busy, rows } = inject('network')
const { t, te } = useI18n()
const dialog = ref()
onMounted(() => dialog.value.showModal())

const title = computed(() =>
  te('network.' + props.review.action) ? l(props.review.action) : props.review.action
)
const split = computed(() => splitPlan(props.review.plan.steps))
const uniform = computed(() => uniformPlan(split.value.changed))
const warnings = computed(() =>
  [...(props.review.warnings || []), ...(props.review.plan.warnings || [])].map((w) => w.message || w)
)
// what the job installs, for software upgrades: "paper 26.3 (build 12)"
const target = computed(() => {
  const tg = props.review.request?.target
  if (!tg) return ''
  if (tg.artifact && !tg.type) return l('uploadedJar')
  return [tg.type, tg.version || l('latest'), tg.build && `(build ${tg.build})`].filter(Boolean).join(' ')
})
const member = (id) => (rows?.value || []).find((r) => r.serverId === id)
const jarLike = (c) => c.kind === 'jar' || c.kind === 'plugin'
const isPreview = computed(() => !!props.review.save)
</script>
<template>
  <dialog ref="dialog" class="box plan-review" @cancel.prevent="!busy && $emit('close')">
    <header class="plan-head">
      <div>
        <h2>{{ title }}</h2>
        <p v-if="!isPreview && review.plan.steps?.length" class="plan-sub">
          <span v-if="target" class="plan-target"><SoftwareIcon :software="review.request.target.type" :size="16" />{{ target }}</span>
          <span>{{ t('network.planCount', { n: split.changed.length }, split.changed.length) }}</span>
          <span v-if="split.skipped.length">{{ t('network.planSkipped', { n: split.skipped.length }) }}</span>
        </p>
      </div>
      <button class="plan-close" type="button" :aria-label="l('cancel')" :disabled="busy" @click="$emit('close')">
        <Icon name="close" />
      </button>
    </header>

    <div class="plan-body">
      <p v-if="review.changed" class="plan-alert" role="alert">{{ l('changed') }}</p>
      <ul v-if="warnings.length" class="plan-warnings">
        <li v-for="w in warnings" :key="w">{{ w }}
          <router-link v-if="guessedAddress(w)" to="/network/nodes" @click="$emit('close')">{{ l('nodes') }}</router-link>
        </li>
      </ul>

      <div v-for="(c, i) in review.changes" :key="'d' + i" class="plan-diff">
        <strong>{{ c.summary || c.path }}</strong>
        <pre>{{ diff(c) }}</pre>
      </div>

      <template v-if="uniform">
        <section class="plan-server">
          <h3>{{ l('planEach') }}</h3>
          <ol class="plan-changes">
            <li v-for="(st, i) in uniform.steps" :key="i" :class="{ muted: st.rollback, first: st.kind === 'backup' }">
              <Icon :name="changeIcon(st.kind)" />
              <div>
                <template v-if="st.rollback">{{ l('rollbackCopy') }}</template>
                <template v-else-if="i === uniform.varyIndex && jarLike(st)">
                  <span>{{ l('planReplace') }}</span><code v-if="st.path">{{ st.path }}</code>
                  <strong v-if="uniform.to">→ {{ uniform.to }}</strong>
                </template>
                <template v-else-if="st.summary">
                  <code v-if="st.path && st.kind !== 'backup'">{{ st.path }}</code><span>{{ sentence(st.summary) }}</span>
                </template>
                <template v-else>
                  <code v-if="st.path">{{ st.path }}</code><span>{{ te('network.planKind.' + st.kind) ? l('planKind.' + st.kind) : sentence(st.kind) }}</span>
                </template>
              </div>
            </li>
          </ol>
        </section>
        <section class="plan-server">
          <h3>{{ l('targets') }} · {{ uniform.rows.length }}</h3>
          <table class="plan-table">
            <tbody>
              <tr v-for="r in uniform.rows" :key="r.serverId || r.name">
                <td class="plan-name">
                  <SoftwareIcon v-if="member(r.serverId)" :software="member(r.serverId).software" :size="16" />
                  <span>{{ r.name }}</span>
                </td>
                <td class="plan-node">{{ member(r.serverId)?.nodeName }}</td>
                <td class="plan-from">
                  <span v-if="r.from">{{ r.from }}</span><template v-if="r.to"> → <strong>{{ r.to }}</strong></template>
                  <small v-for="n in r.notes" :key="n">{{ n }}</small>
                </td>
              </tr>
            </tbody>
          </table>
        </section>
      </template>

      <section v-for="s in uniform ? [] : split.changed" :key="s.serverId || s.name" class="plan-server">
        <h3>
          <SoftwareIcon v-if="member(s.serverId)" :software="member(s.serverId).software" :size="18" />
          {{ s.name }}
          <small v-if="member(s.serverId)?.nodeName">{{ member(s.serverId).nodeName }}</small>
        </h3>
        <ol class="plan-changes">
          <li
            v-for="(c, j) in s.changes"
            :key="j"
            :class="{ muted: isRollbackCopy(c), first: c.kind === 'backup' }"
          >
            <Icon :name="changeIcon(c.kind)" />
            <div>
              <template v-if="jarLike(c) && transition(c.summary)">
                <code v-if="c.path">{{ c.path }}</code>
                <span class="plan-transition"
                  ><span>{{ transition(c.summary).from }}</span> → <strong>{{ transition(c.summary).to }}</strong></span
                >
              </template>
              <template v-else-if="isRollbackCopy(c)">{{ l('rollbackCopy') }}</template>
              <template v-else>
                <code v-if="c.path && c.kind !== 'backup'">{{ c.path }}</code>
                <span>{{ sentence(c.summary) }}</span>
              </template>
              <pre v-if="c.before || c.after">{{ diff(c) }}</pre>
              <small v-if="c.truncated">{{ l('truncated') }}</small>
            </div>
          </li>
          <li v-for="cmd in s.commands" :key="cmd">
            <Icon name="console" />
            <div><code>{{ cmd }}</code></div>
          </li>
        </ol>
        <p v-for="n in s.notes" :key="n" class="plan-note">{{ n }}</p>
      </section>

      <details v-if="split.skipped.length" class="plan-skipped">
        <summary>{{ l('skip') }} · {{ split.skipped.length }}</summary>
        <div v-for="s in split.skipped" :key="s.serverId || s.name">
          <strong>{{ s.name }}</strong>
          <span>{{ s.notes.join(' ') }}</span>
        </div>
      </details>

      <p v-if="!split.changed.length && !review.changes?.length" class="plan-empty">{{ l('planNothing') }}</p>
    </div>

    <footer class="plan-foot">
      <Btn :disabled="busy" @click="$emit('close')">{{ l('cancel') }}</Btn>
      <Btn
        color="primary"
        :disabled="busy || (!review.save && !review.plan.hash) || (!isPreview && !split.changed.length && !review.changes?.length)"
        @click="$emit('confirm')"
        >{{
          isPreview || !split.changed.length
            ? l('confirm')
            : t('network.planRun', { n: split.changed.length }, split.changed.length)
        }}</Btn
      >
    </footer>
  </dialog>
</template>
