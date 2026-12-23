import { createRouter, createWebHistory } from 'vue-router'
import AppShell from '../components/AppShell.vue'
import { useAuthStore } from '../stores/auth'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('../views/LoginView.vue'),
      meta: { public: true, title: '登录' },
    },
    {
      path: '/',
      component: AppShell,
      children: [
        {
          path: '',
          redirect: { name: 'clients' },
        },
        {
          path: 'clients',
          name: 'clients',
          component: () => import('../views/ClientsView.vue'),
          meta: { title: '客户端', admin: true },
        },
        {
          path: 'nodes',
          name: 'nodes',
          component: () => import('../views/NodesView.vue'),
          meta: { title: '资源节点', admin: true },
        },
        {
          path: 'users',
          name: 'users',
          component: () => import('../views/UsersView.vue'),
          meta: { title: '用户管理', admin: true },
        },
        {
          path: 'pipelines',
          name: 'pipelines',
          component: () => import('../views/PipelinesView.vue'),
          meta: { title: '管线' },
        },
        {
          path: 'jobs',
          name: 'jobs',
          component: () => import('../views/JobsView.vue'),
          meta: { title: '任务中心' },
        },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
  scrollBehavior: () => ({ top: 0 }),
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (!auth.user && auth.token) {
    try {
      await auth.refresh()
    } catch {
      // Never render protected views until the server has confirmed the role.
      if (!to.meta.public) return { name: 'login', query: { reason: 'expired' } }
    }
  }
  if (!to.meta.public && !auth.isAuthenticated) {
    return { name: 'login', query: { redirect: to.fullPath } }
  }
  if (to.meta.admin && !auth.isAdmin) return { name: 'jobs' }
  if (to.name === 'login' && auth.isAuthenticated) {
    return '/'
  }
  const title = to.name === 'jobs' && !auth.isAdmin ? '我的任务' : to.meta.title
  document.title = `${String(title ?? '控制台')} · Mahoujin`
  return true
})

export default router
