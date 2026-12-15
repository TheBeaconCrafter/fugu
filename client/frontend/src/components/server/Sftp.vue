<script setup>
import { ref, computed, onMounted, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import CopyButton from './CopyButton.vue'

const { t } = useI18n()
const api = inject('api')

const props = defineProps({
  server: { type: Object, required: true }
})

const publicHost = props.server.node.publicHost
const host = ((publicHost !== '127.0.0.1' && publicHost !== 'localhost') ? publicHost : window.location.hostname) + ':' + props.server.node.sftpPort
const user = ref('')
const connectUrl = computed(() => user.value ? `sftp://${encodeURIComponent(user.value)}@${host}` : '')

onMounted(async () => {
  const u = await api.self.get()
  user.value = `${u.email}#${props.server.id}`
})
</script>

<template>
  <section class="card sftp-info">
    <div class="card-header">
      <div>
        <h2 class="card-title" v-text="t('servers.SFTPInfo')" />
        <p class="card-subtitle" v-text="t('servers.SftpDescription')" />
      </div>
    </div>
    <dl class="key-values">
      <div class="kv">
        <dt>{{ t('common.Host') }}/{{ t('common.Port') }}</dt>
        <dd><code class="truncate">{{ host }}</code><copy-button :text="host" /></dd>
      </div>
      <div class="kv">
        <dt v-text="t('users.Username')" />
        <dd>
          <code v-if="user" class="truncate">{{ user }}</code>
          <span v-else class="skeleton" style="width: 12rem" />
          <copy-button v-if="user" :text="user" />
        </dd>
      </div>
      <div class="kv">
        <dt v-text="t('users.Password')" />
        <dd class="text-muted" v-text="t('users.AccountPassword')" />
      </div>
    </dl>
    <div class="form-actions">
      <a v-if="connectUrl" class="button primary" :href="connectUrl"><icon name="sftp" />{{ t('servers.SftpConnection') }}</a>
    </div>
  </section>
</template>
