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
          name: 'overview',
          component: () => import('../views/OverviewView.vue'),
          meta: { title: '集群总览', subtitle: '掌握算力状态与任务流转' },
        },
        {
          path: 'nodes',
          name: 'nodes',
          component: () => import('../views/NodesView.vue'),
          meta: { title: '资源节点', subtitle: '查看 client 上报的生成资源与健康状态' },
        },
        {
          path: 'pipelines',
          name: 'pipelines',
          component: () => import('../views/PipelinesView.vue'),
          meta: { title: '管线管理', subtitle: '编排可复用的生成工作流' },
        },
        {
          path: 'jobs',
          name: 'jobs',
          component: () => import('../views/JobsView.vue'),
          meta: { title: '任务中心', subtitle: '提交、追踪并获取生成产物' },
        },
      ],
    },
    { path: '/:pathMatch(.*)*', redirect: '/' },
  ],
  scrollBehavior: () => ({ top: 0 }),
})

router.beforeEach((to) => {
  const auth = useAuthStore()
  if (!to.meta.public && !auth.isAuthenticated) {
    return { name: 'login', query: { redirect: to.fullPath } }
  }
  if (to.name === 'login' && auth.isAuthenticated) {
    const redirect = typeof to.query.redirect === 'string' ? to.query.redirect : '/'
    return redirect
  }
  document.title = `${String(to.meta.title ?? '控制台')} · Mahoujin`
  return true
})

export default router
