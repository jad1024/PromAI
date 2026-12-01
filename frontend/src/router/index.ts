import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'Login',
    component: () => import('../views/Login.vue'),
    meta: { title: '登录', noAuth: true },
  },
  {
    path: '/',
    redirect: '/login',
  },
  {
    path: '/dashboard',
    name: 'Dashboard',
    component: () => import('../views/Dashboard.vue'),
    meta: { title: '控制台', icon: 'Odometer' },
  },
  {
    path: '/pipeline',
    name: 'Pipeline',
    component: () => import('../views/Pipeline.vue'),
    meta: { title: '告警驱动巡检', icon: 'Connection' },
  },
  {
    path: '/business-topology',
    name: 'BusinessTopology',
    component: () => import('../views/BusinessTopology.vue'),
    meta: { title: '业务透视', icon: 'Share' },
  },
  {
    path: '/bi',
    name: 'BI',
    component: () => import('../views/BI.vue'),
    meta: { title: '健康大屏', icon: 'DataAnalysis' },
  },
  {
    path: '/firemap',
    name: 'Firemap',
    component: () => import('../views/Firemap.vue'),
    meta: { title: '灭火图', icon: 'Aim' },
  },
  {
    path: '/polaris',
    name: 'Polaris',
    component: () => import('../views/Polaris.vue'),
    meta: { title: '北极星', icon: 'Star' },
  },
  {
    path: '/eventwall',
    name: 'EventWall',
    component: () => import('../views/EventWall.vue'),
    meta: { title: '事件墙', icon: 'Files' },
  },
  {
    path: '/datasources',
    name: 'DataSources',
    component: () => import('../views/DataSources.vue'),
    meta: { title: '数据源管理', icon: 'Connection' },
  },
  {
    path: '/notifications',
    name: 'Notifications',
    component: () => import('../views/Notifications.vue'),
    meta: { title: '通知渠道', icon: 'Bell' },
  },
  {
    path: '/cronjobs',
    name: 'CronJobs',
    component: () => import('../views/CronJobs.vue'),
    meta: { title: '定时任务', icon: 'Clock' },
  },
  {
    path: '/reports',
    name: 'Reports',
    component: () => import('../views/Reports.vue'),
    meta: { title: '报告管理', icon: 'Document' },
  },
  {
    path: '/metrics',
    name: 'Metrics',
    component: () => import('../views/Metrics.vue'),
    meta: { title: '指标配置', icon: 'TrendCharts' },
  },
  {
    path: '/settings',
    name: 'Settings',
    component: () => import('../views/Settings.vue'),
    meta: { title: '系统设置', icon: 'Setting' },
  },
  {
    path: '/inspection',
    name: 'Inspection',
    component: () => import('../views/Inspection.vue'),
    meta: { title: '触发巡检', icon: 'Monitor' },
  },
  {
    path: '/inspect-records',
    name: 'InspectRecords',
    component: () => import('../views/InspectRecords.vue'),
    meta: { title: '巡检记录', icon: 'List' },
  },
  {
    path: '/portscan',
    name: 'PortScan',
    component: () => import('../views/PortScan.vue'),
    meta: { title: '敏感端口检测', icon: 'Aim' },
  },
  {
    path: '/templates',
    name: 'Templates',
    component: () => import('../views/InspectionTemplates.vue'),
    meta: { title: '巡检模板', icon: 'Collection' },
  },
  {
    path: '/ai',
    name: 'AiChat',
    component: () => import('../views/AiChat.vue'),
    meta: { title: 'AI 助手', icon: 'MagicStick' },
  },
  {
    path: '/skills',
    name: 'Skills',
    component: () => import('../views/Skills.vue'),
    meta: { title: 'Skill 管理', icon: 'Tools' },
  },
  // ===== Alerting =================================================================
  {
    path: '/alerts',
    name: 'AlertInstances',
    component: () => import('../views/AlertInstances.vue'),
    meta: { title: '实时告警', icon: 'Warning' },
  },
  {
    path: '/alert-rules',
    name: 'AlertRules',
    component: () => import('../views/AlertRules.vue'),
    meta: { title: '告警规则', icon: 'AlarmClock' },
  },
  {
    path: '/alert-silences',
    name: 'AlertSilences',
    component: () => import('../views/AlertSilences.vue'),
    meta: { title: '告警静默', icon: 'Mute' },
  },
  {
    path: '/alert-inhibits',
    name: 'AlertInhibits',
    component: () => import('../views/AlertInhibits.vue'),
    meta: { title: '抑制规则', icon: 'Filter' },
  },
  {
    path: '/alert-expectations',
    name: 'InspectionExpectations',
    component: () => import('../views/InspectionExpectations.vue'),
    meta: { title: '预期行为', icon: 'Aim' },
  },
  {
    path: '/alert-routes',
    name: 'AlertRoutes',
    component: () => import('../views/AlertRoutes.vue'),
    meta: { title: '通知路由', icon: 'Share' },
  },
  {
    path: '/alert-sources',
    name: 'AlertSources',
    component: () => import('../views/AlertSources.vue'),
    meta: { title: '告警源管理', icon: 'Link' },
  },
  {
    path: '/alert-history',
    name: 'AlertHistory',
    component: () => import('../views/AlertHistory.vue'),
    meta: { title: '告警历史', icon: 'Histogram' },
  },
  {
    path: '/alert-events',
    name: 'AlertEvents',
    component: () => import('../views/AlertEvents.vue'),
    meta: { title: '事件聚合', icon: 'Files' },
  },
  {
    path: '/aggregation-notify',
    name: 'AggregationNotify',
    component: () => import('../views/AggregationNotify.vue'),
    meta: { title: '聚合通知规则', icon: 'Files' },
  },
  {
    path: '/log-analysis',
    name: 'LogAnalysis',
    component: () => import('../views/LogAnalysis.vue'),
    meta: { title: '日志分析', icon: 'Search' },
  },
  {
    path: '/trace-analysis',
    name: 'TraceAnalysis',
    component: () => import('../views/TraceAnalysis.vue'),
    meta: { title: '链路分析', icon: 'Connection' },
  },
  {
    path: '/user-manual',
    name: 'UserManual',
    component: () => import('../views/UserManual.vue'),
    meta: { title: '使用手册', icon: 'Reading' },
  },
  {
    path: '/autoscaling',
    name: 'AutoScaling',
    component: () => import('../views/AutoScaling.vue'),
    meta: { title: '弹性伸缩 AS', icon: 'Sort' },
  },
]

const router = createRouter({
  history: createWebHistory('/promai/'),
  routes,
})

router.beforeEach((to, _from, next) => {
  const token = localStorage.getItem('token')
  if (to.meta.noAuth) {
    next()
    return
  }
  if (!token) {
    next('/login')
    return
  }
  next()
})

export default router
