<script setup>
import { inject } from 'vue'
import { useI18n } from 'vue-i18n'
import OAuth from '@/components/ui/OAuth.vue'
import Tab from '@/components/ui/Tab.vue'
import Tabs from '@/components/ui/Tabs.vue'

import Password from './self/Password.vue'
import Preferences from './self/Preferences.vue'
import Security from './self/Security.vue'
import Sessions from './self/Sessions.vue'
import UserDetails from './self/Details.vue'

const { t } = useI18n()
const api = inject('api')
</script>

<template>
  <div class="page self-page">
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('common.shell.Account')" />
        <p class="page-description" v-text="t('users.AccountDescription')" />
      </div>
    </div>
    <div class="self">
      <tabs anchors class="self-tabs">
        <tab id="preferences" :title="t('users.Preferences')" icon="settings" hotkey="t s">
          <preferences />
        </tab>
        <tab v-if="api.auth.hasScope('self.edit')" id="account" :title="t('users.Profile')" icon="account" hotkey="t a">
          <user-details />
        </tab>
        <tab v-if="api.auth.hasScope('self.edit')" id="changepassword" :title="t('users.Password')" icon="lock" hotkey="t p">
          <password />
        </tab>
        <tab v-if="api.auth.hasScope('self.edit')" id="security" :title="t('users.Security')" icon="2fa" hotkey="t 2">
          <security />
        </tab>
        <tab v-if="api.auth.hasScope('login')" id="sessions" :title="t('users.sessions.Sessions')" icon="sessions">
          <sessions />
        </tab>
        <tab v-if="api.auth.hasScope('self.clients')" id="oauth" :title="t('oauth.Clients')" icon="api" hotkey="t o">
          <section class="card self-section oauth-section">
            <header class="self-section-header">
              <h2 class="self-section-title" v-text="t('oauth.Clients')" />
            </header>
            <o-auth />
          </section>
        </tab>
      </tabs>
    </div>
  </div>
</template>
