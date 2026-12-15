import { createRouter, createWebHistory } from 'vue-router'
import makeRoutes from './routes'
import defaultRoute from './defaultRoute'
import { canOpenRoute } from '@/utils/shell'

export default function(api) {
  const router = createRouter({
    history: createWebHistory(),
    linkExactActiveClass: 'active',
    routes: makeRoutes(api),
    scrollBehavior (to, from, savedPosition) {
      if (savedPosition) {
        return savedPosition
      }
      // switching a tab (or a sidebar section) only changes the hash
      if (to.path === from.path && to.hash !== from.hash) {
        return false
      }
      if (to.hash) {
        return { selector: to.hash }
      }
      return { left: 0, top: 0 }
    }
  })

  router.beforeEach((to) => {
    if (to.meta.noAuth && !to.meta.anyAuth && api.auth.isLoggedIn()) {
        return defaultRoute(api)
    }

    if (!to.meta.noAuth && !api.auth.isLoggedIn()) {
      sessionStorage.setItem('returnTo', JSON.stringify({
        name: to.name,
        params: to.params,
        hash: to.hash,
        query: to.query
      }))
      return { name: 'Login' }
    }

    if (!to.meta.noAuth && !canOpenRoute(to.meta, s => api.auth.hasScope(s))) {
      return defaultRoute(api)
    }

    return true
  })

  return router
}
