import { useUserStore } from '@/pinia/modules/user'
import { checkSystemInit } from '@/api/init'
import { ElMessage } from 'element-plus'
import i18n from '@/i18n'
import NProgress from 'nprogress'
import 'nprogress/nprogress.css'
import { recoverDynamicImport } from '@/utils/dynamicImportRecovery'
import { adminConsoleInstanceId } from '@/utils/adminConsoleLink'

NProgress.configure({ showSpinner: false })

// Cache init status to avoid checking on every navigation
let initStatusChecked = false
let needsInit = false
const INIT_CHECK_INTERVAL = 5 * 60 * 1000 // Re-check every 5 minutes
let lastInitCheck = 0

// resetInitCache 供初始化成功后的页面调用，强制下次路由守卫重新查询初始化状态
export function resetInitCache() {
  initStatusChecked = false
  needsInit = false
  lastInitCheck = 0
}

async function checkInitStatus() {
  const now = Date.now()
  if (initStatusChecked && (now - lastInitCheck) < INIT_CHECK_INTERVAL) {
    return needsInit
  }
  try {
    const response = await checkSystemInit()
    if (response && (response.code === 200) && response.data) {
      needsInit = response.data.needInit === true
      initStatusChecked = true
      lastInitCheck = now
    }
  } catch (error) {
    console.warn('Init status check failed, using cached result')
    // On error, keep using cached value (default false)
  }
  return needsInit
}

export function setupRouterGuards(router) {
  router.onError((error) => {
    NProgress.done()
    console.error('路由加载失败:', error)
    if (recoverDynamicImport(error, {
      entryUrl: import.meta.url,
      storage: () => window.sessionStorage,
      reload: () => window.location.reload()
    })) {
      return
    }
    ElMessage.error(i18n.global.t('common.loadFailed'))
  })

  const publicPaths = new Set(['/home', '/login', '/forgot-password', '/oauth2/callback', '/init', '/admin/login'])
  const superAdminPaths = [
    '/admin/config', '/admin/performance', '/admin/logs',
    '/admin/oauth2-providers', '/admin/announcements'
  ]

  router.beforeEach(async (to) => {
    NProgress.start()
    const userStore = useUserStore()

    if (to.name === 'SystemInit') initStatusChecked = false
    const requiresInit = await checkInitStatus()
    if (requiresInit) return to.name === 'SystemInit' ? true : '/init'
    if (to.name === 'SystemInit') return '/home'

    // Existing linked administrators can still return from OAuth2 sign-in.
    const currentURL = new URL(window.location.href)
    const oauth2Token = currentURL.searchParams.get('oauth2_token')
    if (oauth2Token) {
      currentURL.searchParams.delete('oauth2_token')
      currentURL.searchParams.delete('username')
      window.history.replaceState({}, document.title, currentURL.pathname + currentURL.search + currentURL.hash)
      userStore.setToken(oauth2Token)
      const session = await userStore.fetchUserInfo()
      if (session.success && userStore.isAnyAdmin) return '/admin/dashboard'
      userStore.clearUserData()
      return '/login'
    }

    if (publicPaths.has(to.path) || to.meta.shareMode) return true
    const consoleId = to.name === 'AdminInstances' ? adminConsoleInstanceId(to.query.consoleInstanceId) : ''
    const loginTarget = consoleId ? { name: 'AdminLogin', query: { consoleInstanceId: consoleId } } : '/login'
    if (!userStore.token) return to.path === '/' ? '/home' : loginTarget

    const valid = userStore.user
      ? await userStore.checkUserStatus()
      : (await userStore.fetchUserInfo()).success
    if (!valid || !userStore.isAnyAdmin) {
      userStore.clearUserData()
      return loginTarget
    }

    if (to.path === '/') return '/admin/dashboard'
    if (userStore.isNormalAdmin && superAdminPaths.some(path => to.path === path || to.path.startsWith(path + '/'))) {
      ElMessage.warning(i18n.global.t('navbar.noPermission'))
      return '/admin/dashboard'
    }
    return true
  })

  router.afterEach((to) => {
    NProgress.done()
    const title = to.meta.title ? i18n.global.t(to.meta.title) : ''
    document.title = title ? `${title} - OneClickVirt` : 'OneClickVirt'
  })
}
