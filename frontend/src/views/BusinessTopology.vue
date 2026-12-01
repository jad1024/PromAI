<template>
  <div class="bt">
    <div class="bt-tools">
      <ApiProbeConfig :nodes="tree" :all-hosts="allProbeHosts" :config-id="configId" @save="onProbeSave" @changed="reloadProbeData" />
      <ThresholdConfig @change="onThresholdChange" />
      <el-select v-model="configId" placeholder="选择华为云配置" size="small" style="width: 190px" @change="onConfigChange">
        <el-option v-for="c in configs" :key="c.id" :label="c.name" :value="c.id!" />
      </el-select>
      <el-button size="small" @click="load(true)">⟳ 刷新</el-button>
      <span v-if="metrics?.updated_at" class="bt-updated" :title="'CES 指标返回时间：' + metrics.updated_at">
        数据 {{ metrics.updated_at.slice(11) }}
      </span>
      <el-select v-model="refreshSec" size="small" style="width: 132px" @change="onRefreshChange" title="自动刷新间隔（只拉指标，不重建资源树）">
        <el-option v-for="o in refreshOptions" :key="o.value" :label="o.label" :value="o.value" />
      </el-select>
      <el-select v-model="compare" size="small" style="width: 136px" @change="onCompareChange" title="流量环比基准：上周同日可规避周末无业务导致周一环比失真">
        <el-option v-for="o in compareOptions" :key="o.value" :label="o.label" :value="o.value" />
      </el-select>
      <el-button size="small" type="success" plain @click="openProbeDialog">▶ 立即拨测</el-button>
      <span class="bt-probe-interval" title="主动拨测周期；0=关闭主动拨测，仅手动立即拨测">
        周期
        <el-select v-model="probeIntervalSec" size="small" style="width: 96px" @change="onProbeIntervalChange">
          <el-option v-for="o in probeIntervalOptions" :key="o.value" :label="o.label" :value="o.value" />
        </el-select>
      </span>
      <el-button size="small" type="warning" plain :loading="aiLoading" @click="runAIAnalysis">✦ AI 根因分析</el-button>
      <el-button size="small" type="primary" plain @click="cfgOpen = true">⚙ 配置</el-button>
    </div>

    <!-- 立即拨测：自由选择要探测的业务任务（单个/多个/全部） -->
    <el-dialog v-model="probeDialogOpen" title="立即拨测 · 选择服务" width="520px" :close-on-click-modal="false">
      <div class="bt-pd">
        <div class="bt-pd-bar">
          <el-button size="small" @click="selectAllProbe(true)">全选</el-button>
          <el-button size="small" @click="selectAllProbe(false)">清空</el-button>
          <span class="bt-pd-tip">已选 {{ probeSelected.length }} / {{ probeTasks.length }} 个服务（不选则拨测全部）</span>
        </div>
        <div class="bt-pd-list">
          <label v-for="t in probeTasks" :key="t.key" class="bt-pd-item">
            <input type="checkbox" :value="t.key" v-model="probeSelected" />
            <span class="bt-pd-name">{{ t.name }}</span>
            <span class="bt-pd-meta">{{ probeTypeLabel(t.targetType) }} · {{ t.apiCount }} API</span>
          </label>
          <div v-if="!probeTasks.length" class="bt-pd-empty">暂无拨测任务，请先通过「API 探测配置」新建业务任务</div>
        </div>
      </div>
      <template #footer>
        <el-button size="small" @click="probeDialogOpen = false">取消</el-button>
        <el-button size="small" type="primary" :loading="probeRunning" @click="confirmRunProbe">开始拨测</el-button>
      </template>
    </el-dialog>

    <div v-if="error" class="bt-error">
      <span>{{ error }}</span>
      <el-button size="small" type="primary" plain @click="cfgOpen = true">去配置</el-button>
    </div>

    <!-- AI 根因分析结果面板：多 ELB 同时异常时定位真正的源头 -->
    <div v-if="aiPanelOpen" class="bt-ai-panel">
      <div class="bt-ai-head">
        <span class="bt-ai-title">✦ AI 根因分析</span>
        <span v-if="aiStats" class="bt-ai-stats">
          资源 {{ aiStats.total }} · 严重 {{ aiStats.crit }} · 警告 {{ aiStats.warn }}
        </span>
        <span class="bt-ai-spacer"></span>
        <el-button size="small" text @click="aiPanelOpen = false">收起</el-button>
      </div>
      <div v-if="aiLoading" class="bt-ai-body bt-ai-muted">正在分析上下游依赖与故障链，请稍候…</div>
      <div v-else-if="aiError" class="bt-ai-body bt-ai-err">{{ aiError }}</div>
      <div v-else class="bt-ai-body bt-ai-md" v-html="aiText"></div>
      <div v-if="aiModel" class="bt-ai-foot">模型 {{ aiModel }}<span v-if="aiRefID"> · 记录 {{ aiRefID }}</span></div>
    </div>

    <!-- 非 host 层：概览 KPI/筛选 + 灭火图画布 + 业务 API 探测；host 层：三栏链路视图 -->
    <template v-if="!isChain">
      <div v-if="globalStatus !== 'ok'" class="bt-global-alert" :class="globalStatus">
        ⚠ {{ globalStatus === 'crit' ? '严重' : '高负载' }}：项目并发
        {{ Math.round(metrics?.concurrency || 0).toLocaleString() }} 已超过阈值
        {{ (globalStatus === 'crit' ? thresholds.connCrit : thresholds.connWarn).toLocaleString() }}，可能影响全部 ELB 入口
      </div>
      <BusinessOverview
        :nodes="displayNodes"
        :host-total-override="metrics?.host_count"
        :elb-total-override="metrics?.elb_count"
        :level-label="levelNames[currentLevel] || '节点'"
        :level-names="levelNames"
        v-model:mode="viewMode"
        v-model:query="query"
        v-model:filter="filter"
        @change="filteredNodes = $event"
        @drill="drill"
      />
      <BusinessFiremap
        v-if="viewMode === 'firemap'"
        :nodes="filteredNodes"
        :query="query"
        :path="crumbPath"
        :current-name="currentName"
        :title="levelTitle"
        :thresholds="thresholds"
        badge="来自华为云 API"
        @drill="drill"
        @crumb="goCrumb"
      />
      <ApiProbePanel :nodes="probePanelNodes" @drill="drill" />
    </template>
    <div v-else class="bt-chainwrap">
      <div class="bt-backbar">
        <el-button size="small" @click="goUp">‹ 返回{{ chainAggregate ? 'ELB 列表' : (levelNames[parentLevel] || '上层') }}</el-button>
        <span class="bt-crumbtext">{{ breadcrumbText }}</span>
        <el-button size="small" @click="resetDrill">⌂ 回到 ELB 列表</el-button>
      </div>
      <BusinessChainView
        :aggregate="chainAggregate"
        :thresholds="thresholds"
        :compare-label="compareLabel"
        :kpis="chainData.kpis"
        :listeners="chainData.listeners"
        :hosts="chainData.hosts"
        :editable="false"
        :badge="''"
        :title="'链路透视 · ' + currentName"
        meta="数据时间 {time} · 公网流量 → ELB/监听器 → 后端组绑定的真实主机 · 异常置顶标红"
        elb-tag="来自 ECS / ELB API"
        :traffic-mode="chainData.trafficMode"
        :traffic="chainData.traffic"
        :eip="chainData.eip"
        :bandwidth="chainData.bandwidth"
        :flow-in="chainData.flowIn"
        :flow-out="chainData.flowOut"
      />
    </div>

    <el-dialog v-model="cfgOpen" title="华为云 API 配置" width="560px">
      <p class="bt-tip">凭证仅用于查询 CES / ELB / ECS 资源树，保存后加密存储。入口直接是 ELB 列表（项目层已去掉）；流量与负载指标来自 CES，伸缩组（AS）请在独立页面查看。</p>
      <el-table :data="configs" size="small" v-if="configs.length" style="margin-bottom: 12px">
        <el-table-column prop="name" label="名称" />
        <el-table-column prop="region" label="区域" width="110" />
        <el-table-column label="状态" width="90">
          <template #default="{ row }"><span :class="row.last_test_ok ? 'bt-ok' : 'bt-danger'">{{ row.last_test_ok ? '连通' : (row.last_test_msg ? '异常' : '未测') }}</span></template>
        </el-table-column>
        <el-table-column label="操作" width="120">
          <template #default="{ row }">
            <el-button link size="small" @click="editConfig(row)">编辑</el-button>
            <el-button link size="small" type="danger" @click="removeConfig(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-form :model="form" label-width="110px" size="small">
        <el-form-item label="名称"><el-input v-model="form.name" placeholder="如 华为云生产" /></el-form-item>
        <el-form-item label="区域"><el-input v-model="form.region" placeholder="cn-north-4" /></el-form-item>
        <el-form-item label="项目 ID"><el-input v-model="form.project_id" placeholder="华为云 project_id" /></el-form-item>
        <el-form-item label="Access Key"><el-input v-model="form.access_key" placeholder="AK" /></el-form-item>
        <el-form-item label="Secret Key"><el-input v-model="form.secret_key" type="password" show-password placeholder="SK" /></el-form-item>
        <el-form-item label="BU 标签键"><el-input v-model="form.bu_tag_key" placeholder="默认 所属1" /></el-form-item>
        <el-form-item label="项目标签键"><el-input v-model="form.ep_name_tag_key" placeholder="默认 Project" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button size="small" @click="testConfig">测试连通</el-button>
        <el-button size="small" @click="cfgOpen = false">取消</el-button>
        <el-button size="small" type="primary" @click="submitConfig">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import BusinessFiremap from '../components/BusinessFiremap.vue'
import BusinessChainView from '../components/BusinessChainView.vue'
import BusinessOverview from '../components/BusinessOverview.vue'
import ApiProbePanel from '../components/ApiProbePanel.vue'
import ApiProbeConfig from '../components/ApiProbeConfig.vue'
import ThresholdConfig from '../components/ThresholdConfig.vue'
import { marked } from 'marked'
import { buildProbes, statusFromProbes, withAggregatedApi } from '../utils/probe-config'
import { loadThresholds, statusByValue, statusByChange, statusByUsage, effectiveUsagePct, worstStatus, MB, type AlertThresholds } from '../utils/thresholds'
import {
  getHWConfigs, saveHWConfig, deleteHWConfig, testHWConfig, getHWTopology, getHWMetrics,
  getProbeConfigs, saveProbeConfig, getProbeResults, runProbe, triggerHuaweiAIAnalyze,
  getProbeSettings, saveProbeSettings,
  type HWCloudConfig, type HWTopoNode, type HWTopoResponse, type HWMetricsResponse, type HWMetricsHost, type HWMetricsELB,
  type HWAIResource, type HWAIBody, type ProbeConfigGroup, type ProbeResultItem,
} from '../api'
import type {
  ChainStatus, ChainRole, ChainListener, ChainHost, ChainViewData, ChainTraffic,
} from '../types/chain'
import type { FiremapNode, FiremapLevel, FiremapStatus, FaultItem, ApiProbeConfig as ProbeCfg, ProbeMember, ProbeTargetType } from '../types/firemap'

// 层级名称（与下钻路径一一对应）。
const levelNames: Record<string, string> = {
  project: '项目', elb: 'ELB', listener: '监听器', pool: '后端组', host: '主机',
}

const configs = ref<HWCloudConfig[]>([])
const configId = ref<number | undefined>(undefined)
const data = ref<HWTopoResponse | null>(null)
const metrics = ref<HWMetricsResponse | null>(null)
const error = ref('')
const cfgOpen = ref(false)
const form = ref<HWCloudConfig>(emptyForm())

// ----- AI 根因分析状态 -----
const aiPanelOpen = ref(false)
const aiLoading = ref(false)
const aiText = ref('')
const aiError = ref('')
const aiModel = ref('')
const aiRefID = ref('')
const aiStats = ref<{ total: number; crit: number; warn: number } | null>(null)

// ----- 灭火图下钻状态 -----
// path = 从顶层一路点进去的祖先节点链；当前画布节点 = path 末节点的 children（无 path 则为 tree）。
// 全程由 path 推导，避免"当前层"与"已点节点"不同步。
const tree = ref<FiremapNode[]>([])
const path = ref<FiremapNode[]>([])
const viewMode = ref<'firemap' | 'list'>('firemap')
const query = ref('')
const filter = ref<'all' | FiremapStatus>('all')
const filteredNodes = ref<FiremapNode[]>([])
// 独立业务任务（biz: 前缀）的探测结果与业务名：只在探测面板展示，不回写灭火图树。
const bizResults = ref<ProbeResultItem[]>([])
const bizNames = ref<Record<string, string>>({})

// 探测面板 = 当前视图的树节点 + 独立业务任务虚拟节点。
// 独立任务没有对应树节点，构造成无子节点的 elb 层节点，点击下钻会被 drill() 安全忽略。
const probePanelNodes = computed<FiremapNode[]>(() => {
  const out: FiremapNode[] = [...filteredNodes.value]
  const byKey = new Map<string, ProbeResultItem[]>()
  for (const r of bizResults.value) {
    const key = r.pool_key || r.listener_key || ''
    if (!key.startsWith('biz:')) continue
    const arr = byKey.get(key) || []
    arr.push(r)
    byKey.set(key, arr)
  }
  for (const [key, rs] of byKey) {
    out.push({
      key, name: bizNames.value[key] || key.replace(/^biz:/, ''),
      level: 'elb', status: 'ok', size: 1,
      sub: '独立业务任务',
      api: rs.map(r => ({
        key: r.key, name: r.name, method: r.method, path: r.path,
        status: r.status, code: r.code, latency: r.latency, rate: r.rate,
        checkedAt: r.checked_at, target: r.target, targetType: r.target_type, targetHost: r.target_host,
      })),
    })
  }
  return out
})

const currentNodes = computed<FiremapNode[]>(() => path.value.length ? (path.value[path.value.length - 1].children || []) : tree.value)
// 项目/ELB 层展示子孙 API 的聚合，监听器层展示自身 API。
const displayNodes = computed<FiremapNode[]>(() => withAggregatedApi(currentNodes.value))
const currentLevel = computed<FiremapLevel>(() => currentNodes.value[0]?.level || 'elb')
// 去掉独立的监听器下钻层：顶层点 ELB 即进入链路视图（CES 监听器指标作为组内一行展示），
// 原监听器卡片层不再单独出现。监听器节点仍可作为链路内过滤维度。
const isChain = computed(() => {
  const lv = path.value[path.value.length - 1]?.level
  return lv === 'elb' || lv === 'listener'
})
// 从 ELB 进入链路：右栏默认展示该 ELB 全部后端主机，而不是只显示第一个监听器。
const chainAggregate = computed(() => path.value[path.value.length - 1]?.level === 'elb')
const crumbPath = computed(() => path.value)
const currentName = computed(() => path.value[path.value.length - 1]?.name || '')
const parentLevel = computed<FiremapLevel>(() => {
  if (isChain.value) return path.value.length > 1 ? (path.value[path.value.length - 2]?.level || 'elb') : 'elb'
  return path.value.length ? path.value[path.value.length - 1].level : 'elb'
})
const breadcrumbText = computed(() => path.value.map(n => n.name).join(' › '))
const levelTitle = computed(() => {
  const lv = currentLevel.value
  const next = lv === 'elb' ? '链路视图（含监听器 CES 指标与后端主机）' : '链路'
  return `业务透视 · ${levelNames[lv] || lv}（点击下钻到${next}）`
})

// 异常阈值：应用内配置，改动后立刻对已加载的指标重新着色并上透。
const thresholds = ref<AlertThresholds>(loadThresholds())
// 并发是项目级指标：超阈值时显示全局提示，不把每张 ELB 卡片无差别染红。
const globalStatus = ref<FiremapStatus>('ok')
function onThresholdChange(t: AlertThresholds) {
  thresholds.value = t
  applyMetricStatus()
}

function resetFilter() { query.value = ''; filter.value = 'all' }
function drill(node: FiremapNode) {
  // 监听器是末端：进入即展示链路视图；其它层必须有下层节点才可下钻。
  if (node.level !== 'listener' && (!node.children || !node.children.length)) return
  path.value.push(node)
  resetFilter()
}
function goCrumb(index: number) { path.value = path.value.slice(0, index); resetFilter() }
function goUp() { path.value = path.value.slice(0, -1); resetFilter() }
function resetDrill() { path.value = []; resetFilter() }

// 刷新后恢复下钻位置：path 持有旧树节点引用，重建树后必须按 key 在新树上重新定位。
// 若某一层节点已消失（ELB 被删/改名），恢复到最后仍存在的那一层，不强制回顶层。
function currentDrillKeys(): string[] { return path.value.map(n => n.key) }
function restoreDrill(keys: string[]) {
  if (!keys.length) { path.value = []; return }
  const restored: FiremapNode[] = []
  let nodes = tree.value
  for (const key of keys) {
    const n = nodes.find(x => x.key === key)
    if (!n) break
    restored.push(n)
    nodes = n.children || []
  }
  path.value = restored
}

// ----- 自动刷新 -----
// 0 = 关闭。后端指标有 60s 短缓存，自动刷新走 refresh=1 强制拉取 CES；
// 只刷新指标与拨测结果，不重建资源树，避免每次都 7s 全量拉 ELB/监听器。
const REFRESH_KEY = 'promai_bt_refresh_sec'
const refreshOptions = [
  { label: '自动刷新：关', value: 0 },
  { label: '自动刷新：30 秒', value: 30 },
  { label: '自动刷新：1 分钟', value: 60 },
  { label: '自动刷新：2 分钟', value: 120 },
  { label: '自动刷新：5 分钟', value: 300 },
]
function loadRefreshSec(): number {
  const n = Number(localStorage.getItem(REFRESH_KEY) ?? 0)
  return refreshOptions.some(o => o.value === n) ? n : 0
}
const refreshSec = ref<number>(loadRefreshSec())
let refreshTimer: ReturnType<typeof setInterval> | undefined
function scheduleRefresh() {
  if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = undefined }
  if (refreshSec.value > 0) {
    refreshTimer = setInterval(() => { void refreshMetrics() }, refreshSec.value * 1000)
  }
}
function onRefreshChange() {
  localStorage.setItem(REFRESH_KEY, String(refreshSec.value))
  scheduleRefresh()
}

// ----- 流量环比基准 -----
// wow=上周同日（默认，规避周末无业务导致周一环比失真）；dod=昨日同期。
// 切换后立即重新拉指标（两个基准各走后端独立缓存，不会串数据）。
type HWCompare = 'dod' | 'wow'
const COMPARE_KEY = 'promai_bt_compare'
const compareOptions: { label: string; value: HWCompare }[] = [
  { label: '环比：上周同日', value: 'wow' },
  { label: '环比：昨日同期', value: 'dod' },
]
function loadCompare(): HWCompare {
  const v = localStorage.getItem(COMPARE_KEY)
  return v === 'dod' || v === 'wow' ? v : 'wow'
}
const compare = ref<HWCompare>(loadCompare())
// 前端展示用的基准文案，优先用后端回传值，缺省时按本地选择推导。
const compareLabel = computed(() => metrics.value?.compare_label || (compare.value === 'dod' ? '昨日同期' : '上周同日'))
function onCompareChange() {
  localStorage.setItem(COMPARE_KEY, compare.value)
  void load(false)
}
async function refreshMetrics() {
  const cid = configId.value
  if (!cid || error.value) return
  const r = await getHWMetrics(cid, true, compare.value).catch(() => null)
  if (r) metrics.value = r.data
  applyMetricStatus()
  const pr = await getProbeResults().catch(() => null)
  if (pr) { applyProbeResults(pr.data.items || []); applyMetricStatus() }
}

// ----- API 探测配置：按后端服务器组保存到后端 SQLite，结果写回树 -----
function applyProbe(nodes: FiremapNode[], key: string, uriPrefix: string, configs: ProbeCfg[], target?: string, targetType?: ProbeTargetType, dyn?: {
  tagKey: string; tagValue: string; asGroupID: string; asGroupName: string; targetPort: number
}): boolean {
  for (const n of nodes) {
    if (n.key === key) {
      n.uriPrefix = uriPrefix
      if (target !== undefined) n.probeTarget = target
      if (targetType) n.probeTargetType = targetType
      if (dyn) {
        n.probeTagKey = dyn.tagKey
        n.probeTagValue = dyn.tagValue
        n.probeASGroupID = dyn.asGroupID
        n.probeASGroupName = dyn.asGroupName
        n.probeTargetPort = dyn.targetPort
      }
      n.apiConfig = configs.map(c => ({ ...c }))
      n.api = buildProbes(n, uriPrefix, n.apiConfig, n.probeTargetType)
      // 状态不在此处直接覆盖：统一由 rollupStatus 合并「指标 + 拨测 + 子孙」。
      n.sub = (n.sub || '').split(' · ')[0] + ' · ' + n.api.length + ' 个 API · ' + uriPrefix
      return true
    }
    if (n.children?.length && applyProbe(n.children, key, uriPrefix, configs, target, targetType, dyn)) {
      return true
    }
  }
  return false
}

// 后端结果分流：biz: 前缀=独立业务任务，只在探测面板展示；其它=真实后端组，回写灭火图树。
function applyProbeResults(items: ProbeResultItem[]) {
  bizResults.value = items.filter(i => (i.pool_key || i.listener_key || '').startsWith('biz:'))
  const byKey = new Map<string, ProbeResultItem[]>()
  items.forEach(i => {
    const key = i.pool_key || i.listener_key
    if (!key || key.startsWith('biz:')) return
    const arr = byKey.get(key) || []
    arr.push(i)
    byKey.set(key, arr)
  })
  const visit = (nodes: FiremapNode[]) => nodes.forEach(n => {
    const rs = byKey.get(n.key)
    if (rs?.length) {
      n.api = rs.map(r => ({
        key: r.key, name: r.name, method: r.method, path: r.path,
        status: r.status, code: r.code, latency: r.latency, rate: r.rate,
        checkedAt: r.checked_at, target: r.target, targetType: r.target_type, targetHost: r.target_host,
      }))
      n.sub = (n.sub || '').split(' · ')[0] + ' · ' + n.api.length + ' 个 API · ' + (n.uriPrefix || '')
    }
    if (n.children?.length) visit(n.children)
  })
  visit(tree.value)
  rollupStatus(tree.value)
  filteredNodes.value = filteredNodes.value.slice()
}

async function onProbeSave(p: {
  key: string; name: string; project: string; elb: string
  targetType: ProbeTargetType; target: string; uriPrefix: string
  tagKey: string; tagValue: string; asGroupID: string; asGroupName: string; targetPort: number
  configs: ProbeCfg[]
}) {
  try {
    await saveProbeConfig({
      pool_key: p.key, pool_name: p.name, project: p.project, elb: p.elb,
      target_type: p.targetType, target: p.target, uri_prefix: p.uriPrefix,
      cloud_config_id: configId.value || 0,
      tag_key: p.tagKey, tag_value: p.tagValue,
      as_group_id: p.asGroupID, as_group_name: p.asGroupName, target_port: p.targetPort,
      configs: p.configs.map(c => ({ name: c.name, method: c.method, rel_path: c.relPath, expect: c.expect, timeout: c.timeout, enabled: c.enabled })),
    })
    applyProbe(tree.value, p.key, p.uriPrefix, p.configs, p.target, p.targetType, {
      tagKey: p.tagKey, tagValue: p.tagValue, asGroupID: p.asGroupID, asGroupName: p.asGroupName, targetPort: p.targetPort,
    })
    rollupStatus(tree.value)
    ElMessage.success('配置已保存到后端')
    const isDynamic = p.targetType === 'ecs_tag' || p.targetType === 'as_group'
    if (p.target || isDynamic) {
      await doRunProbe(p.key)
      ElMessage.success('已对该任务触发拨测')
    }
    filteredNodes.value = filteredNodes.value.slice()
  } catch (e: any) { ElMessage.error(e?.message || '保存配置失败') }
}

// 业务任务被删除或解除绑定后，重新拉取配置与结果，保证面板与弹窗一致。
async function reloadProbeData() {
  if (!configId.value) return
  try {
    const [cfgRes, resultRes] = await Promise.all([getProbeConfigs(), getProbeResults()])
    const groups: ProbeConfigGroup[] = cfgRes.data.items || []
    const names: Record<string, string> = {}
    groups.forEach(g => {
      const k = g.pool_key || g.listener_key || ''
      if (k.startsWith('biz:')) names[k] = g.pool_name || g.listener_name || k.replace(/^biz:/, '')
    })
    bizNames.value = names
    applyProbeResults(resultRes.data.items || [])
    applyMetricStatus()
  } catch { /* 刷新失败不影响当前视图 */ }
}

// ----- AI 根因分析 -----
// 把当前视图的树打平为带上下游关系的资源快照，交给后端 AI 分析多 ELB 同时异常的真正源头。
function flattenForAI(nodes: FiremapNode[], parentName = '', out: HWAIResource[] = []): HWAIResource[] {
  for (const n of nodes) {
    const faults = (n.faults || []).map(f => `${f.level} ${f.name} ${f.metric}`.trim())
    const allFaults = (n.allFaults || []).map(f => `${f.level} ${f.name} ${f.metric}`.trim())
    // 取该节点下最异常主机的 CPU/内存，避免信息丢失。
    const worstHost = (n.chain?.hosts || []).slice().sort((a, b) => {
      const rank = { crit: 3, warn: 2, ok: 1 } as Record<string, number>
      return (rank[b.status] || 0) - (rank[a.status] || 0) || b.cpu - a.cpu
    })[0]
    out.push({
      name: n.name,
      level: n.level,
      status: n.status,
      parent: parentName,
      sub: n.sub,
      faults,
      all_faults: allFaults,
      in_bps: n.inBps, out_bps: n.outBps,
      public_in_bps: n.publicInBps, public_out_bps: n.publicOutBps,
      private_in_bps: n.privateInBps, private_out_bps: n.privateOutBps,
      in_change: n.inChange, out_change: n.outChange,
      cpu: worstHost?.cpu ?? null,
      mem: worstHost?.mem ?? null,
    })
    if (n.children?.length) flattenForAI(n.children, n.name, out)
  }
  return out
}

async function runAIAnalysis() {
  if (aiLoading.value) return
  // 以当前画布为准：下钻时用当前层的节点，否则用整棵树。
  const source = filteredNodes.value.length ? filteredNodes.value : tree.value
  const resources = flattenForAI(source)
  // 从探测面板结果收集失败项。
  const probes = probePanelNodes.value.flatMap(n =>
    (n.api || []).filter(p => p.status !== 'ok').map(p => ({
      name: `${n.name} / ${p.name}`,
      host: p.targetHost || p.target || n.name,
      status: p.status === 'timeout' ? 'timeout' : 'crit',
      detail: `${p.status === 'timeout' ? '探测超时' : 'HTTP ' + p.code}，耗时 ${p.latency}ms，成功率 ${p.rate}%${p.path ? '，路径 ' + p.path : ''}`,
    }))
  )
  if (!resources.length && !probes.length) {
    ElMessage.warning('当前视图没有可分析的资源')
    return
  }
  aiPanelOpen.value = true
  aiLoading.value = true
  aiError.value = ''
  aiText.value = ''
  const scope = path.value.length ? (path.value[path.value.length - 1].level || 'elb') : 'all'
  const body: HWAIBody = {
    config_id: configId.value || 0,
    scope,
    resources,
    probes,
  }
  try {
    const r = await triggerHuaweiAIAnalyze(body)
    if (r.data.success) {
      aiText.value = marked.parse(r.data.text || '') as string
      aiModel.value = r.data.model || ''
      aiRefID.value = r.data.ref_id || ''
      aiStats.value = r.data.stats || null
    } else {
      aiError.value = r.data.error || 'AI 分析失败'
    }
  } catch (e: any) {
    aiError.value = e?.message || 'AI 分析请求失败，请确认已配置 AI 模型'
  } finally {
    aiLoading.value = false
  }
}

// 真实数据：把华为云资源树适配为「ELB → 监听器」两层灭火图。
// 后端树是 BU → 项目 → ELB → 监听器 → 后端组 → 主机；这里把 BU 和项目都展开，
// 顶层直接是可点击的 ELB 卡片（用户要求去掉项目层）。链路视图的主机与后端组
// 仍由 chainData 从原始树遍历收集，数据不会丢。
// 后端把「真实 ELB」与「监听器」都标成 type=elb，靠 id 前缀区分：
//   elb:<uuid>      → 负载均衡器（顶层）
//   listener:<uuid> → 监听器（点进去即三栏链路视图）
function adaptTree(res: HWTopoResponse): FiremapNode[] {
  const statusOf = (s?: string) => s === 'crit' ? 'crit' as const : s === 'warn' ? 'warn' as const : 'ok' as const
  const nodeOf = (n: HWTopoNode): FiremapNode | null => {
    // 主机不在灭火图里展示；后端组保留为配置节点（点击监听器仍直接进入链路视图）。
    if (n.id?.startsWith('host:') || n.id?.startsWith('member:')) return null
    const level: FiremapLevel = n.id?.startsWith('listener:') ? 'listener'
      : (n.id?.startsWith('pool:') || n.type === 'pool') ? 'pool' : 'elb'
    const children = (n.children || [])
      .map(nodeOf)
      .filter((x): x is FiremapNode => x !== null)
    // 节点名直接用华为云 ELB API 的 name（如 IMServer_443-8080），
    // 只在历史缓存含原始枚举时做最小替换，不再拼接协议文案。
    const name = (n.name || '').replace(/TERMINATED_HTTPS/g, 'HTTPS')
    return {
      key: n.id, name, level,
      status: statusOf(n.status), size: Math.max(1, Math.min(5, 1 + children.length)),
      sub: n.meta || '', children,
      members: level === 'pool' ? (n.members || []).map(m => ({ ...m })) : undefined,
    }
  }
  const raw = res.tree || []
  // 展开 BU 与项目，收集所有真实 ELB 节点（id 前缀 elb:）。
  const projects: HWTopoNode[] = []
  for (const root of raw) {
    if (root.type === 'bu') {
      for (const p of root.children || []) projects.push(p)
    } else if (root.type === 'project') {
      projects.push(root)
    }
  }
  const elbs: FiremapNode[] = []
  for (const p of projects) {
    if (p.type !== 'project') continue
    for (const e of p.children || []) {
      if (!e.id?.startsWith('elb:')) continue
      const node = nodeOf(e)
      if (!node) continue
      node.project = p.name
      node.sub = `${p.name} · ${node.sub || ''}`
      // 项目名透传给监听器，拨测配置元数据仍保留归属。
      for (const lis of node.children || []) lis.project = p.name
      elbs.push(node)
    }
  }
  // 兼容后端未来直接返回 ELB 根节点的形态，避免适配后画布为空。
  if (!elbs.length) {
    const visit = (ns: HWTopoNode[]) => ns.forEach(n => {
      if (n.id?.startsWith('elb:')) {
        const node = nodeOf(n)
        if (node) elbs.push(node)
      } else visit(n.children || [])
    })
    visit(raw)
  }
  return elbs
}

function emptyForm(): HWCloudConfig {
  return { name: '', region: 'cn-north-4', project_id: '', access_key: '', secret_key: '', bu_tag_key: '所属1', ep_name_tag_key: 'Project', enabled: true }
}

function guessRole(name: string): ChainRole {
  if (/netty|quote|报价/i.test(name)) return 'netty'
  if (/api|gateway|match/i.test(name)) return 'api'
  if (/admin|newserver|manage/i.test(name)) return 'admin'
  return 'base'
}

// TERMINATED_HTTPS 是华为云 ELB 的标准监听器协议：HTTPS 在 ELB 上终结证书，
// ELB → 后端走 HTTP。只在 meta/sub 里作为技术信息展示，不作为节点主标题。
function protocolLabel(proto: string): string {
  if (/TERMINATED_HTTPS/i.test(proto)) return 'HTTPS（证书卸载到 ELB）'
  if (/^HTTPS$/i.test(proto)) return 'HTTPS'
  if (/^HTTP$/i.test(proto)) return 'HTTP'
  if (/^TCP$/i.test(proto)) return 'TCP'
  if (/^UDP$/i.test(proto)) return 'UDP'
  return proto || '—'
}

// ---- 异常逐层上透 ----
// 原始资源树：ELB → 监听器 → 后端组 → 成员主机。灭火图只展示 ELB / 监听器两层，
// 但主机负载必须能「一层层」传到监听器卡片，因此同时建立：
//   elbId      → hostIds   （ELB 卡片自身负载）
//   listenerId → hostIds   （监听器卡片负载，这是「下钻后仍看不到异常」的关键修复）
//   elbId      → faults    （带资源名与指标明细，供逐层展示故障项）
interface HostBinding {
  elbHosts: Map<string, string[]>       // elb 裸 id -> host:<uuid>
  listenerHosts: Map<string, string[]>  // listener:<uuid> -> host:<uuid>
}
function rawHostBindings(): HostBinding {
  const elbHosts = new Map<string, string[]>()
  const listenerHosts = new Map<string, string[]>()
  const visit = (n: HWTopoNode, elbId: string, listenerId: string) => {
    const curElb = n.id?.startsWith('elb:') ? n.id.slice(4) : elbId
    const curLis = n.id?.startsWith('listener:') ? n.id : listenerId
    const isHost = n.type === 'host' || n.id?.startsWith('host:') || n.id?.startsWith('member:')
    if (curElb && curLis && isHost && n.id) {
      const a = elbHosts.get(curElb) || []; a.push(n.id); elbHosts.set(curElb, a)
      const b = listenerHosts.get(curLis) || []; b.push(n.id); listenerHosts.set(curLis, b)
    }
    ;(n.children || []).forEach(c => visit(c, curElb, curLis))
  }
  ;(data.value?.tree || []).forEach(n => visit(n, '', ''))
  return { elbHosts, listenerHosts }
}

const bare = (k: string) => k.startsWith('host:') ? k.slice(5) : k

// 主机 CPU/内存 → 故障项（带资源名 + 具体指标），逐层向上携带。
function hostFault(hid: string, hm: HWMetricsHost | undefined, t: AlertThresholds): FaultItem | null {
  if (!hm) return null
  const cpu = statusByValue(hm.cpu >= 0 ? hm.cpu : undefined, t.cpuWarn, t.cpuCrit)
  const mem = statusByValue(hm.mem >= 0 ? hm.mem : undefined, t.memWarn, t.memCrit)
  const st = worstStatus(cpu, mem)
  if (st === 'ok') return null
  const parts: string[] = []
  if (cpu !== 'ok') parts.push(`CPU ${Math.round(hm.cpu)}%`)
  if (mem !== 'ok') parts.push(`内存 ${Math.round(hm.mem)}%`)
  return { level: 'host', name: hm.name || bare(hid), metric: parts.join(' · '), status: st }
}

// 环比文案：突增/突降都带符号，0 保持不变。
// null（基准为 0 不可比）与 undefined 都显示「—」，不参与异常判定。
function changeText(v?: number | null): string {
  if (v === undefined || v === null || !Number.isFinite(v)) return '—'
  return `${v > 0 ? '+' : ''}${v.toFixed(0)}%`
}
function fmtUsageFault(v?: number): string {
  return v === undefined || !Number.isFinite(v) || v < 0 ? '—' : v.toFixed(0) + '%'
}

// ELB 流量环比故障项：只检测公网（EIP）入/出网，内网与 CES 总量环比不参与异常判定。
// 原因：内网流量是「ELB 总量 - 公网」推算值，总量又含内网，二者都会把公网波动重复放大，
// 造成同一波动在总/内/公三处重复告警、信息杂乱。公网是真实 EIP 指标，口径最可信。
// EIP 无 SYS.VPC 权限时 public_available=false，公网数据不可信，此时不产生环比告警。
function elbFlowFaults(n: FiremapNode, em: HWMetricsELB | undefined, t: AlertThresholds): { faults: FaultItem[]; worst: FiremapStatus } {
  const faults: FaultItem[] = []
  let worst: FiremapStatus = 'ok'
  const splitOK = em?.public_available !== false
  const metrics = splitOK ? [
    { label: '公网入网', change: em?.public_in_change },
    { label: '公网出网', change: em?.public_out_change },
  ] : []
  for (const m of metrics) {
    const s = statusByChange(m.change, t.changeWarn, t.changeCrit)
    if (s === 'ok' || m.change === null || m.change === undefined) continue
    const v = m.change
    faults.push({
      level: 'elb', name: n.name,
      metric: `${m.label}环比${v > 0 ? '突增' : '突降'} ${changeText(v)}`,
      status: s,
    })
    worst = worstStatus(worst, s)
  }
  // 带宽使用率：优先真实规格，否则按可配置基准估算；按阈值判定高负载/严重。
  const bwBase = t.defaultBandwidthMbps
  const usages = [
    { label: '入网带宽使用', v: effectiveUsagePct(em?.in_usage_pct, em?.in_mbps, bwBase) },
    { label: '出网带宽使用', v: effectiveUsagePct(em?.out_usage_pct, em?.out_mbps, bwBase) },
  ]
  for (const u of usages) {
    const s = statusByUsage(u.v, t.usageWarn, t.usageCrit)
    if (s === 'ok') continue
    faults.push({
      level: 'elb', name: n.name,
      metric: `${u.label} ${fmtUsageFault(u.v)}`,
      status: s,
    })
    worst = worstStatus(worst, s)
  }
  return { faults, worst }
}

// 自底向上取最严重状态，并把「自身故障项 + 全部子孙故障项」聚到 allFaults。
// 这样每一层卡片都能看到「哪个 ELB / 哪个监听器 / 哪台主机 / 什么指标」异常。
function rollupStatus(nodes: FiremapNode[]): FiremapStatus {
  let worst: FiremapStatus = 'ok'
  for (const n of nodes) {
    const childWorst = n.children?.length ? rollupStatus(n.children) : 'ok'
    n.status = worstStatus(n.metricStatus, statusFromProbes(n.api || []), childWorst)
    const merged = [...(n.faults || []), ...(n.children || []).flatMap(c => c.allFaults || [])]
    const seen = new Set<string>()
    n.allFaults = merged.filter(f => {
      const k = `${f.level}|${f.name}|${f.metric}|${f.status}`
      if (seen.has(k)) return false
      seen.add(k); return true
    })
    worst = worstStatus(worst, n.status)
  }
  return worst
}

// 用 CES 指标按「异常阈值」重算状态；纯前端着色，不写华为云告警规则。
// 关键点：主机负载既算到所属监听器，也算到所属 ELB，逐层都能独立看到异常。
function applyMetricStatus() {
  if (!tree.value.length) return
  const m = metrics.value
  const t = thresholds.value
  const lisById = new Map((m?.listeners || []).map(x => [x.id, x]))
  const hostById = new Map((m?.hosts || []).map(x => [x.id, x]))
  const elbById = new Map((m?.elbs || []).map(x => [x.id, x]))
  const { elbHosts, listenerHosts } = rawHostBindings()
  // 项目级并发单独作为全局提示，不参与单个 ELB 的着色。
  globalStatus.value = statusByValue(m?.concurrency, t.connWarn, t.connCrit)

  const setMetric = (n: FiremapNode) => {
    const faults: FaultItem[] = []
    if (n.level === 'listener') {
      const lm = lisById.get(n.key.startsWith('listener:') ? n.key.slice(9) : n.key)
      const inS = statusByValue(lm ? lm.in_bps / MB : undefined, t.inWarn, t.inCrit)
      const outS = statusByValue(lm ? lm.out_bps / MB : undefined, t.outWarn, t.outCrit)
      // ① 监听器自身流量
      if (inS !== 'ok') faults.push({ level: 'listener', name: n.name, metric: `入网 ${((lm?.in_bps || 0) / MB).toFixed(1)} MB/s`, status: inS })
      if (outS !== 'ok') faults.push({ level: 'listener', name: n.name, metric: `出网 ${((lm?.out_bps || 0) / MB).toFixed(1)} MB/s`, status: outS })
      // ② 监听器绑定的后端主机负载（之前完全缺失，导致下钻后异常消失）
      let hostWorst: FiremapStatus = 'ok'
      for (const hid of listenerHosts.get(n.key) || []) {
        const f = hostFault(hid, hostById.get(bare(hid)), t)
        if (f) { faults.push(f); hostWorst = worstStatus(hostWorst, f.status) }
      }
      n.metricStatus = worstStatus(inS, outS, hostWorst)
    } else if (n.level === 'elb') {
      // ELB 卡片：实时内外网流量 + 与昨日同期环比 + 其下全部主机的负载。
      const elbID = n.key.startsWith('elb:') ? n.key.slice(4) : n.key
      const em = elbById.get(elbID)
      n.inBps = em?.in_bps
      n.outBps = em?.out_bps
      n.publicInBps = em?.public_in_bps
      n.publicOutBps = em?.public_out_bps
      n.privateInBps = em?.private_in_bps
      n.privateOutBps = em?.private_out_bps
      n.bandwidthMbps = em?.bandwidth_mbps
      n.inMbps = em?.in_mbps
      n.outMbps = em?.out_mbps
      n.inUsagePct = em?.in_usage_pct
      n.outUsagePct = em?.out_usage_pct
      n.publicInUsage = em?.public_in_usage_pct
      n.publicOutUsage = em?.public_out_usage_pct
      n.inChange = em?.in_change
      n.outChange = em?.out_change
      n.publicAvailable = em?.public_available
      const flow = elbFlowFaults(n, em, t)
      faults.push(...flow.faults)
      let hostWorst: FiremapStatus = 'ok'
      for (const hid of elbHosts.get(elbID) || []) {
        const f = hostFault(hid, hostById.get(bare(hid)), t)
        if (f) { faults.push(f); hostWorst = worstStatus(hostWorst, f.status) }
      }
      n.metricStatus = worstStatus(flow.worst, hostWorst)
    }
    n.faults = faults.length ? faults : undefined
    ;(n.children || []).forEach(setMetric)
  }
  tree.value.forEach(setMetric)
  rollupStatus(tree.value)
  filteredNodes.value = filteredNodes.value.slice()
}

// 全量 ECS 主机（含 AS 启动但未挂 ELB 的机器）：资源树里每个 host:<uuid> 节点都有
// 「ECS <状态> · <私网IP>[:端口]」的 meta。探测配置需要能覆盖这些机器，而不是
// 只能选 ELB 后端组成员，否则 AS 弹性扩容出来的机器永远无法单独拨测。
const allProbeHosts = computed<ProbeMember[]>(() => {
  const out: ProbeMember[] = []
  const seen = new Set<string>()
  const visit = (nodes: HWTopoNode[]) => {
    for (const n of nodes) {
      if (n.id?.startsWith('host:')) {
        const ipm = n.meta?.match(/(\d+\.\d+\.\d+\.\d+)(?::(\d+))?/)
        const address = ipm?.[1] || ''
        const id = n.id.slice(5)
        if (!seen.has(id)) {
          seen.add(id)
          out.push({ id, name: n.name, address, port: ipm?.[2] ? Number(ipm[2]) : 0 })
        }
      }
      if (n.children?.length) visit(n.children)
    }
  }
  visit(data.value?.tree || [])
  return out
})

// 在原始资源树里定位当前下钻的节点与其父节点（父 ELB / 父监听器）。
function findWithParent(nodes: HWTopoNode[], key: string, parent: HWTopoNode | null = null): { node: HWTopoNode; parent: HWTopoNode | null } | null {
  for (const n of nodes) {
    if (n.id === key) return { node: n, parent }
    const hit = findWithParent(n.children || [], key, n)
    if (hit) return hit
  }
  return null
}

const chainData = computed<ChainViewData>(() => {
  if (data.value) {
    const m = metrics.value
    const allListeners: ChainListener[] = []
    const allHosts: ChainHost[] = []
    // CES 监听器指标的正确维度是 lbaas_instance_id + lbaas_listener_id；
    // 后端已改为查询全部监听器，这里按 id 匹配即可拿到真实 in/out。
    const lisById = new Map((m?.listeners || []).map(x => [x.id, x]))
    // 同一台 ECS 可同时是多个监听器的后端成员，按「监听器+主机」去重而不是仅按主机，
    // 否则切换监听器时右栏主机数会与「绑定 N 台」不一致。
    const seenPair = new Set<string>()

    // 链路视图聚焦当前下钻的监听器：只取它所在 ELB 下的监听器兄弟节点，
    // 主机只取该监听器后端组里真实绑定的成员（member_ids），不再全项目平铺。
    const curKey = path.value[path.value.length - 1]?.key || ''
    const located = findWithParent(data.value.tree || [], curKey)
    const scopeElb = located ? (located.parent?.id.startsWith('elb:') ? located.parent : located.node) : null
    const scopeListeners: HWTopoNode[] = []
    if (scopeElb && scopeElb.id.startsWith('elb:')) {
      for (const ch of scopeElb.children || []) if (ch.id.startsWith('listener:')) scopeListeners.push(ch)
    }
    if (!scopeListeners.length && located) scopeListeners.push(located.node)

    const hostNodeOf = (n: HWTopoNode, listenerKey: string, poolName: string): ChainHost => {
      const st: ChainStatus = n.status === 'crit' ? 'crit' : n.status === 'warn' ? 'warn' : 'ok'
      // meta 形如 "ECS ONLINE · 10.8.1.93:8080"，解析出成员私有 IP 与端口。
      const ipm = n.meta?.match(/(\d+\.\d+\.\d+\.\d+):(\d+)/)
      return { key: n.id, name: n.name, role: guessRole(n.name), as: '—',
        cpu: n.cpu ?? -1, mem: n.mem ?? -1, status: st,
        address: ipm?.[1], port: ipm?.[2] ? Number(ipm[2]) : undefined,
        poolName, listenerKey }
    }

    const hostByIdBare = new Map((m?.hosts || []).map(h => [h.id, h]))
    for (const ln of scopeListeners) {
      const lm = lisById.get(ln.id.slice(9))
      const t = thresholds.value
      // 监听器状态 = 自身流量 + 其绑定主机的 CPU/内存，与灭火图逐层上透保持一致。
      let hostWorst: ChainStatus = 'ok'
      for (const hid of ln.member_ids || []) {
        const hm = hostByIdBare.get(bare(hid))
        if (!hm) continue
        hostWorst = worstStatus(hostWorst,
          statusByValue(hm.cpu >= 0 ? hm.cpu : undefined, t.cpuWarn, t.cpuCrit),
          statusByValue(hm.mem >= 0 ? hm.mem : undefined, t.memWarn, t.memCrit),
        )
      }
      const st: ChainStatus = worstStatus(
        ln.status === 'crit' ? 'crit' : ln.status === 'warn' ? 'warn' : 'ok',
        statusByValue(lm ? lm.in_bps / MB : undefined, t.inWarn, t.inCrit),
        statusByValue(lm ? lm.out_bps / MB : undefined, t.outWarn, t.outCrit),
        hostWorst,
      )
      // 节点名已是 ELB API 的真实 name，协议从 meta 解析，只用于 sub/traffic 的技术说明。
      const proto = (ln.meta || '').match(/(TERMINATED_HTTPS|HTTPS|HTTP|TCP|UDP)/i)?.[1] || ''
      const pool = (ln.children || []).find(c => c.id.startsWith('pool:'))
      const poolName = pool?.name || ''
      // member_ids 是后端 API 直接给出的 ECS 实例 ID；为空时退回 pool 下的 host 节点。
      const memberKeys = new Set(ln.member_ids || [])
      const memberHosts: ChainHost[] = []
      if (pool) {
        for (const h of pool.children || []) {
          if (h.type !== 'host') continue
          if (memberKeys.size && !memberKeys.has(h.id)) continue
          const host = hostNodeOf(h, ln.id, poolName)
          const pairKey = ln.id + '|' + host.key
          if (!seenPair.has(pairKey)) {
            seenPair.add(pairKey)
            memberHosts.push(host)
          }
        }
      }
      allHosts.push(...memberHosts)
      allListeners.push({
        key: ln.id, name: ln.name,
        sub: `${lm ? 'CES 真实指标' : '暂无 CES 数据'} · ${poolName || '无后端组'}`,
        inBps: lm?.in_bps, outBps: lm?.out_bps, elbId: lm?.elb_id || scopeElb?.id.slice(4) || '',
        memberIds: ln.member_ids || [], poolName, protocol: proto,
        traffic: lm && (lm.in_bps > 0 || lm.out_bps > 0) ? 'CES 监听器双维度 · 实时' : '— 该监听器当前无流量数据',
        status: st, chip: st === 'crit' ? '异常' : st === 'warn' ? '高负载' : '正常',
        link: `${memberHosts.length} 台后端主机 · ${poolName || '后端组'}`,
        role: guessRole(ln.name), asKey: '', asName: '弹性伸缩请在独立页面查看',
        cur: 0, min: 0, max: 0, suggest: false, real: true,
      })
    }

    // 用 CES 真实指标覆盖主机 CPU / 内存（资源树本身只有结构，没有利用率）。
    if (m?.hosts?.length) {
      const byId = new Map(m.hosts.map(h => [h.id, h]))
      // 资源树主机节点 id 是 host:<uuid>，CES 指标用的是裸 ECS 实例 ID。
      const bare = (k: string) => k.startsWith('host:') ? k.slice(5) : k
      allHosts.forEach(h => {
        const hm = byId.get(bare(h.key))
        if (!hm) return
        if (hm.cpu >= 0) h.cpu = Math.round(hm.cpu)
        if (hm.mem >= 0) h.mem = Math.round(hm.mem)
        const t = thresholds.value
        const s = worstStatus(
          statusByValue(h.cpu >= 0 ? h.cpu : undefined, t.cpuWarn, t.cpuCrit),
          statusByValue(h.mem >= 0 ? h.mem : undefined, t.memWarn, t.memCrit),
        )
        if (s !== 'ok') h.status = s
      })
    }
    const rank: Record<ChainStatus, number> = { crit: 0, warn: 1, ok: 2 }
    allHosts.sort((a, b) => rank[a.status] - rank[b.status] || a.name.localeCompare(b.name))
    const hosts = allHosts

    const traffic: ChainTraffic | undefined = m ? {
      hasData: m.has_data, reason: m.reason, region: m.region, eip: m.eip, bandwidth: m.bandwidth,
      from: m.from, to: m.to, elbCount: m.elb_count, hostCount: m.host_count,
      inSeries: m.in_series || [], outSeries: m.out_series || [],
      inCurrent: m.in_current, outCurrent: m.out_current, concurrency: m.concurrency, qps: m.qps,
      elbs: (m.elbs || []).map(e => ({
        id: e.id, name: e.name, eip: e.eip,
        inBps: e.in_bps, outBps: e.out_bps,
        publicInBps: e.public_in_bps, publicOutBps: e.public_out_bps,
        privateInBps: e.private_in_bps, privateOutBps: e.private_out_bps,
        bandwidthMbps: e.bandwidth_mbps, inMbps: e.in_mbps, outMbps: e.out_mbps,
        inUsagePct: e.in_usage_pct, outUsagePct: e.out_usage_pct,
        publicInUsage: e.public_in_usage_pct, publicOutUsage: e.public_out_usage_pct,
        inChange: e.in_change, outChange: e.out_change,
        publicInChange: e.public_in_change, publicOutChange: e.public_out_change,
        privateInChange: e.private_in_change, privateOutChange: e.private_out_change,
        publicAvailable: e.public_available,
      })),
    } : undefined
    const trafficMode: ChainViewData['trafficMode'] = m?.has_data ? 'real' : 'empty'

    return {
      kpis: [
        { k: '公网并发（峰值）', v: m?.has_data && m.concurrency > 0 ? Math.round(m.concurrency).toLocaleString() : '—',
          s: m?.has_data ? `来自 CES m1_cps${globalStatus.value !== 'ok' ? ' · 超阈值' : ''}` : '暂无 CES 监控数据',
          cls: globalStatus.value === 'crit' ? 'bad' : '' },
        { k: 'ELB 实例数', v: data.value.kpi.elb_count, s: '来自华为云 ELB API', cls: '' },
        { k: '主机总数', v: data.value.kpi.host_count, s: '来自华为云 ECS API', cls: '' },
        { k: '异常节点', v: data.value.kpi.abnormal, s: '异常后端组', cls: 'bad' },
      ],
      listeners: allListeners.length ? allListeners : [{ key: 'empty', name: '暂无 ELB 监听器', sub: '请检查 IAM 权限或配置', traffic: '— 暂无监听器出入网数据', status: 'ok', chip: '—', link: '—', role: 'api', asKey: '', asName: '—', cur: 0, min: 0, max: 0, suggest: false, real: true }],
      hosts,
      trafficMode,
      traffic,
    }
  }
  return { kpis: [], listeners: [], hosts: [], trafficMode: 'empty' }
})

let loadSeq = 0 // 防止并发 load（切配置/刷新）时旧结果覆盖新结果
async function load(force = false, keepDrill = true) {
  const seq = ++loadSeq
  const keys = keepDrill ? currentDrillKeys() : []
  error.value = ''
  resetDrill()
  if (!configId.value) { error.value = '未配置华为云 API，请点击右上角「配置」新增配置'; return }
  const cid = configId.value
  // topology / metrics / probe 三者互不依赖，全部并行发起：
  // 原先串行 topology → probe → metrics，总耗时是三者之和（20s+）。
  const topoP = getHWTopology(cid, force).catch(() => null)
  const metricsP = getHWMetrics(cid, force, compare.value).catch(() => null)
  const probeP = Promise.all([getProbeConfigs(), getProbeResults()]).catch(() => null)

  // ① 资源树：先渲染骨架，用户无需等待 CES 指标
  const res = await topoP
  if (seq !== loadSeq) return
  if (!res) { error.value = '资源树加载失败，请检查网络或华为云配置'; return }
  if (res.data.error) { error.value = res.data.error; return }
  data.value = res.data
  tree.value = adaptTree(res.data)
  restoreDrill(keys)

  // ② CES 指标：到货后立即着色（后端已并发分批 + 60s 缓存）
  const mr = await metricsP
  if (seq !== loadSeq) return
  if (mr) metrics.value = mr.data
  else metrics.value = { ok: false, has_data: false, reason: 'CES 指标接口请求失败',
    elb_count: 0, host_count: 0, updated_at: '', from: 0, to: 0, period: '',
    in_series: [], out_series: [], in_current: 0, out_current: 0, concurrency: 0, qps: 0, hosts: [], listeners: [], elbs: [] }
  applyMetricStatus()

  // ③ 拨测配置/结果：非关键路径，异步补上并重算上透
  const probe = await probeP
  if (seq !== loadSeq || !probe) return
  const [cfgRes, resultRes] = probe
  const groups: ProbeConfigGroup[] = cfgRes.data.items || []
  // 记录独立业务任务名（ biz: 前缀），供探测面板展示；它们不回写资源树。
  const names: Record<string, string> = {}
  groups.forEach(g => {
    const k = g.pool_key || g.listener_key || ''
    if (k.startsWith('biz:')) names[k] = g.pool_name || g.listener_name || k.replace(/^biz:/, '')
  })
  bizNames.value = names
  groups.forEach(g => applyProbe(tree.value, g.pool_key || g.listener_key || '', g.uri_prefix, g.configs.map(c => ({
    name: c.name, method: c.method, relPath: c.rel_path, expect: c.expect, timeout: c.timeout, enabled: c.enabled,
  })), g.target, g.target_type, {
    tagKey: g.tag_key || '', tagValue: g.tag_value || '',
    asGroupID: g.as_group_id || '', asGroupName: g.as_group_name || '', targetPort: g.target_port || 80,
  }))
  applyProbeResults(resultRes.data.items || [])
  applyMetricStatus()
}
// 切换华为云配置属于换了一整套资源树，旧下钻 key 无意义，直接回顶层。
function onConfigChange() { void load(false, false) }
// ---- 立即拨测：任务选择（单个/多个/全部）----
interface ProbeTaskOpt { key: string; name: string; targetType: string; apiCount: number }
const probeDialogOpen = ref(false)
const probeRunning = ref(false)
const probeTasks = ref<ProbeTaskOpt[]>([])
const probeSelected = ref<string[]>([])

// ---- 主动拨测周期（0=关闭）----
const probeIntervalSec = ref(60)
const probeIntervalOptions = [
  { label: '关闭(0)', value: 0 },
  { label: '15 秒', value: 15 },
  { label: '30 秒', value: 30 },
  { label: '1 分钟', value: 60 },
  { label: '5 分钟', value: 300 },
  { label: '10 分钟', value: 600 },
]

function probeTypeLabel(t?: string) {
  return ({ domain: '公网域名', internal: '内网单机', ecs_tag: 'ECS标签', as_group: 'AS组' } as Record<string, string>)[t || ''] || '域名'
}

async function loadProbeSettings() {
  try {
    probeIntervalSec.value = (await getProbeSettings()).data.interval_sec
  } catch { /* 用默认值 60 */ }
}

async function onProbeIntervalChange(val: number) {
  try {
    await saveProbeSettings(val)
    ElMessage.success(val === 0 ? '已关闭主动拨测（仅手动立即拨测）' : `主动拨测周期已设为 ${val} 秒`)
  } catch (e: any) { ElMessage.error(e?.message || '保存周期失败') }
}

async function openProbeDialog() {
  try {
    const r = await getProbeConfigs()
    probeTasks.value = (r.data.items || []).map(g => ({
      key: g.pool_key || g.listener_key || '',
      name: g.pool_name || g.listener_name || '未命名任务',
      targetType: g.target_type || 'domain',
      apiCount: (g.configs || []).length,
    })).filter(t => !!t.key)
  } catch { probeTasks.value = [] }
  probeSelected.value = []
  probeDialogOpen.value = true
}

function selectAllProbe(on: boolean) {
  probeSelected.value = on ? probeTasks.value.map(t => t.key) : []
}

async function confirmRunProbe() {
  if (probeRunning.value) return
  probeRunning.value = true
  try {
    // 未勾选任何服务时 keys 为空 → 后端拨测全部；勾选则只拨测选中项
    const keys = probeSelected.value.length ? probeSelected.value.slice() : undefined
    const r = await runProbe(keys)
    ElMessage.success(`拨测完成 ${r.data.checked} 项`)
    applyProbeResults(r.data.items || [])
    probeDialogOpen.value = false
  } catch (e: any) { ElMessage.error(e?.message || '拨测失败') }
  finally { probeRunning.value = false }
}

// 保存配置后的自动拨测：只拨测刚保存的那一个任务
async function doRunProbe(key?: string) {
  try {
    const r = await runProbe(key ? [key] : undefined)
    ElMessage.success(`拨测完成 ${r.data.checked} 项`)
    applyProbeResults(r.data.items || [])
  } catch (e: any) { ElMessage.error(e?.message || '拨测失败') }
}
async function loadConfigs() {
  try {
    const res = await getHWConfigs()
    configs.value = res.data.items || []
    if (!configId.value && configs.value.length) configId.value = configs.value[0].id
  } catch (e: any) { ElMessage.error(e?.message || '配置加载失败') }
}
function editConfig(c: HWCloudConfig) { form.value = { ...c } }
async function removeConfig(c: HWCloudConfig) {
  if (!c.id) return
  await ElMessageBox.confirm(`删除配置「${c.name}」？`, '确认', { type: 'warning' })
  await deleteHWConfig(c.id)
  ElMessage.success('已删除')
  if (configId.value === c.id) configId.value = undefined
  await loadConfigs(); await load()
}
async function testConfig() {
  try {
    const r = await testHWConfig(form.value)
    if (r.data.ok) ElMessage.success(r.data.message)
    else ElMessage.error(r.data.message)
  } catch (e: any) { ElMessage.error(e?.message || '测试失败') }
}
async function submitConfig() {
  if (!form.value.name || !form.value.region || !form.value.project_id) {
    ElMessage.warning('名称/区域/项目 ID 必填'); return
  }
  try {
    const r = await saveHWConfig(form.value)
    ElMessage.success('已保存')
    cfgOpen.value = false
    form.value = emptyForm()
    await loadConfigs()
    configId.value = r.data.id
    await load()
  } catch (e: any) { ElMessage.error(e?.message || '保存失败') }
}

onMounted(async () => {
  // 清理旧版本浏览器残留的演示配置键，页面始终加载真实华为云数据。
  localStorage.removeItem('promai_bt_demo')
  scheduleRefresh()
  void loadProbeSettings()
  await loadConfigs()
  await load()
})
onUnmounted(() => {
  if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = undefined }
})
</script>

<style scoped>
.bt { --c-danger:#e5484d; --c-positive:#30a46c; --c-tert:#8a919e; padding:4px 0; }
.bt-tools{display:flex;align-items:center;gap:8px;justify-content:flex-end;margin-bottom:10px}
.bt-updated{font-size:11px;color:var(--c-tert);font-variant-numeric:tabular-nums;white-space:nowrap}
.bt-probe-interval{display:inline-flex;align-items:center;gap:5px;font-size:11px;color:var(--c-tert);white-space:nowrap}
.bt-pd-bar{display:flex;align-items:center;gap:8px;margin-bottom:10px}
.bt-pd-tip{font-size:12px;color:var(--c-tert);margin-left:auto}
.bt-pd-list{max-height:340px;overflow-y:auto;border:1px solid #e8ebf0;border-radius:8px}
.bt-pd-item{display:flex;align-items:center;gap:10px;padding:9px 12px;border-bottom:1px solid #f1f3f6;cursor:pointer;font-size:13px}
.bt-pd-item:hover{background:#f7faff}
.bt-pd-item:last-child{border-bottom:0}
.bt-pd-name{font-weight:600;color:#1f2329}
.bt-pd-meta{margin-left:auto;font-size:11px;color:var(--c-tert)}
.bt-pd-empty{padding:28px;text-align:center;color:var(--c-tert);font-size:12px}
.bt-error{background:#fef0f0;color:var(--c-danger);padding:10px 12px;border-radius:6px;display:flex;align-items:center;justify-content:space-between;font-size:12px;margin-bottom:12px}
.bt-tip{font-size:12px;color:var(--c-tert);margin:0 0 10px}
.bt-ok{color:var(--c-positive)}
.bt-danger{color:var(--c-danger)}
.bt-chainwrap{margin-top:4px}
.bt-backbar{display:flex;align-items:center;gap:12px;margin-bottom:10px}
.bt-crumbtext{font-size:12px;color:var(--c-tert);flex:1}
.bt-global-alert{font-size:13px;padding:9px 13px;border-radius:8px;margin-bottom:10px;background:rgba(245,165,36,.13);color:#b26a00;border:1px solid rgba(245,165,36,.35)}
.bt-global-alert.crit{background:rgba(229,72,77,.11);color:var(--c-danger);border-color:rgba(229,72,77,.32)}
/* AI 根因分析面板 */
.bt-ai-panel{background:#fff;border:1px solid #f0d9a8;border-left:4px solid #e8890c;border-radius:10px;margin-bottom:14px;box-shadow:0 2px 10px rgba(20,40,80,.05);overflow:hidden}
.bt-ai-head{display:flex;align-items:center;gap:12px;padding:10px 14px;background:#fffaf0;border-bottom:1px solid #f6e8cc}
.bt-ai-title{font-size:14px;font-weight:700;color:#b26a00}
.bt-ai-stats{font-size:11px;color:#8a919e;background:#fff;border:1px solid #f0e2c4;padding:2px 8px;border-radius:12px}
.bt-ai-spacer{flex:1}
.bt-ai-body{padding:14px 16px;font-size:13px;line-height:1.7;max-height:420px;overflow:auto}
.bt-ai-muted{color:#8a919e}
.bt-ai-err{color:var(--c-danger)}
.bt-ai-md :deep(h1){font-size:15px;margin:12px 0 6px;color:#1f2d3d}
.bt-ai-md :deep(h2){font-size:14px;margin:14px 0 6px;color:#1f2d3d;border-left:3px solid #e8890c;padding-left:8px}
.bt-ai-md :deep(h3){font-size:13px;margin:10px 0 4px;color:#3c4b5e}
.bt-ai-md :deep(p){margin:6px 0}
.bt-ai-md :deep(ul),.bt-ai-md :deep(ol){margin:6px 0;padding-left:20px}
.bt-ai-md :deep(li){margin:3px 0}
.bt-ai-md :deep(code){background:#f4f6fb;padding:1px 5px;border-radius:4px;font-size:12px}
.bt-ai-foot{padding:7px 16px;border-top:1px solid #f6e8cc;font-size:11px;color:#8a919e;background:#fffdf8}
</style>
