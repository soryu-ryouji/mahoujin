import { createApp } from 'vue'
import { createPinia } from 'pinia'
import App from './App.vue'
import router from './router'
import { useAuthStore } from './stores/auth'
import { getStoredToken, TOKEN_STORAGE_KEY } from './api/client'
import './assets/main.css'

const app = createApp(App)
const pinia = createPinia()

app.use(pinia)
const auth = useAuthStore(pinia)

window.addEventListener('mahoujin:unauthorized', () => {
  auth.logout()
  if (router.currentRoute.value.name !== 'login') {
    void router.replace({ name: 'login', query: { reason: 'expired' } })
  }
})

async function syncIdentity() {
  if (!auth.user || document.hidden) return
  try {
    await auth.refresh()
    if (auth.user && !auth.isAdmin && router.currentRoute.value.meta.admin) {
      await router.replace({ name: 'jobs' })
    }
  } catch {
    // The API client handles revoked tokens. Keep the session on transient network errors.
  }
}

function checkTabSession() {
  if (auth.token !== getStoredToken()) window.location.reload()
}

window.addEventListener('storage', event => {
  if (event.key === TOKEN_STORAGE_KEY || event.key === null) checkTabSession()
})
window.addEventListener('pageshow', event => {
  if (event.persisted) checkTabSession()
})
window.addEventListener('mahoujin:forbidden', syncIdentity)
document.addEventListener('visibilitychange', syncIdentity)
window.setInterval(syncIdentity, 15000)

app.use(router)
void app.mount('#app')
