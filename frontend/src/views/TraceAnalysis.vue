<template>
  <div class="page-container trace-page">
    <div class="trace-hd">
      <div>
        <h2>链路分析</h2>
        <p class="trace-sub">从 Java 应用日志的 traceId / requestId 串出一次请求的调用链，无需额外 APM 系统。业务号（如 qid）不唯一，不能用于串链。</p>
      </div>
      <el-tag v-if="configured" type="success" size="small" effect="plain">● 数据源已连接</el-tag>
      <el-tag v-else type="danger" size="small" effect="plain">● 数据源未配置</el-tag>
    </div>

    <el-alert v-if="!configured" type="warning" :closable="false" class="trace-alert">
      <template #title>链路分析依赖日志数据源。请配置 <code>PROMAI_VICTORIALOGS_URL</code> 并确保 Java 应用日志中包含 traceId / requestId 字段。</template>
    </el-alert>
    <el-alert v-else-if="!loading && !recent.length && !spans.length" type="info" :closable="false" class="trace-alert">
      <template #title>最近日志中未发现 traceId / requestId，链路分析暂无可串链的数据。</template>
      <template #default>
        <div class="trace-guide">
          链路分析要求每条日志带一个全局唯一的请求标识。请在 Java 应用的日志格式里加入 MDC 变量
          <code>%X{traceId:-}</code>，或在日志字段中输出 <code>traceId</code> / <code>requestId</code>；
          由链路过滤器或网关把标识写入 MDC 后，日志分析页即可看到该字段并跳到此处串链。
          业务号（qid、订单号等）会重复，不能作为链路 ID。
        </div>
      </template>
    </el-alert>

    <div class="trace-view-switch">
      <el-button size="small" :type="activeView === 'deps' ? 'primary' : 'default'" plain @click="switchView('deps')">服务依赖图</el-button>
      <el-button size="small" :type="activeView === 'chain' ? 'primary' : 'default'" plain @click="switchView('chain')">单次链路查询</el-button>
      <span class="trace-view-hint">{{ activeView === 'deps' ? '从日志 traceId 聚合出的业务间上下游调用关系' : '按 traceId 串出一次请求的完整日志时间线' }}</span>
    </div>

    <template v-if="activeView === 'deps'">
      <div class="deps-toolbar">
        <el-select v-model="depsRange" size="small" style="width:120px" @change="loadDeps">
          <el-option label="最近 1 小时" value="1h" /><el-option label="最近 6 小时" value="6h" />
          <el-option label="最近 24 小时" value="24h" /><el-option label="最近 7 天" value="7d" />
        </el-select>
        <el-input-number v-model="depsMinCount" size="small" :min="1" :max="100" controls-position="right" style="width:130px" title="边最小调用次数" />
        <el-button size="small" type="primary" :loading="depsLoading" @click="loadDeps">刷新依赖图</el-button>
        <span class="deps-stat" v-if="depsData">共 {{ depsData.traces }} 条链路 · {{ depsData.nodes.length }} 个服务 · {{ depsView.edges.length }} 条调用关系</span>
      </div>
      <div v-if="depsLoading" class="deps-loading">正在从 {{ depsRange }} 日志聚合服务调用关系…</div>
      <div v-else-if="depsData && !depsData.configured" class="deps-loading">日志数据源未配置。</div>
      <div v-else-if="depsData && !depsView.nodes.length" class="deps-loading">
        未发现服务调用关系。请确认 Java 日志包含 traceId / requestId，且日志带 service / app 字段。
      </div>
      <div v-else-if="depsData" class="deps-chart-wrap">
        <svg :viewBox="`0 0 ${depsView.width} ${depsView.height}`" class="deps-svg" preserveAspectRatio="xMidYMin meet">
          <defs>
            <marker id="depArrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M1 1L9 5L1 9" fill="none" :stroke="edgeStroke" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
            </marker>
          </defs>
          <path v-for="(e, i) in depsView.edges" :key="'e' + i" :d="e.path" fill="none" :stroke="e.stroke" :stroke-width="e.width" :opacity="e.opacity" marker-end="url(#depArrow)" />
          <g v-for="n in depsView.nodes" :key="n.name" :transform="`translate(${n.x},${n.y})`">
            <rect x="0" y="0" :width="depsView.nodeW" :height="depsView.nodeH" rx="8" :fill="n.fill" :stroke="n.stroke" stroke-width="1" />
            <text :x="depsView.nodeW / 2" y="19" text-anchor="middle" dominant-baseline="central" class="deps-node-name">{{ n.label }}</text>
            <text :x="depsView.nodeW / 2" y="36" text-anchor="middle" dominant-baseline="central" class="deps-node-sub">出 {{ n.call_count }} · 入 {{ n.called_count }}<tspan v-if="n.errors"> · 错 {{ n.errors }}</tspan></text>
          </g>
        </svg>
        <div class="deps-legend">
          <span><i class="dep-line normal"></i> 正常调用</span>
          <span><i class="dep-line err"></i> 关联 error 日志</span>
          <span class="deps-note">线条粗细 = 调用次数；箭头方向 = 调用方向（A 的日志先于 B）</span>
        </div>
      </div>
      <div v-if="depsData && depsView.nodes.length" class="deps-table-wrap">
        <h4>调用关系明细</h4>
        <el-table :data="depsData.edges" size="small" border max-height="320">
          <el-table-column prop="from" label="调用方" min-width="140" />
          <el-table-column prop="to" label="被调方" min-width="140" />
          <el-table-column prop="count" label="调用次数" width="100" sortable />
          <el-table-column prop="errors" label="异常次数" width="100" sortable />
        </el-table>
      </div>
    </template>

    <template v-else>
    <div class="trace-bar">
      <el-input v-model="traceId" size="small" placeholder="输入 traceId / requestId，或从下方最近链路中选择" clearable
                @keyup.enter="doQuery" style="flex:1; max-width:560px" />
      <el-select v-model="linkField" size="small" style="width:126px" @change="loadRecent">
        <el-option label="自动识别" value="auto" /><el-option label="traceId" value="trace_id" />
        <el-option label="requestId" value="request_id" />
      </el-select>
      <el-select v-model="range" size="small" style="width:120px">
        <el-option label="最近 1 小时" value="1h" /><el-option label="最近 6 小时" value="6h" />
        <el-option label="最近 24 小时" value="24h" /><el-option label="最近 7 天" value="7d" />
      </el-select>
      <el-button type="primary" size="small" :loading="loading" @click="doQuery">查询链路</el-button>
    </div>

    <div v-if="spans.length" class="trace-result">
      <div class="trace-summary">
        <el-tag type="primary" size="small">{{ fieldLabel }}: {{ traceId }}</el-tag>
        <span>共 {{ spans.length }} 个日志节点</span>
        <span v-if="firstAt() && lastAt()">时间跨度 {{ firstAt() }} → {{ lastAt() }}</span>
        <span v-if="spans.length > 100">仅展示前 100 条，共 {{ spans.length }} 条</span>
      </div>
      <el-timeline>
        <el-timeline-item v-for="(s, i) in visibleSpans" :key="i"
                          :timestamp="s.time || '—'" placement="top"
                          :color="spanColor(s.level || '')">
          <div class="trace-span">
            <div class="trace-span-hd">
              <el-tag v-if="s.service" size="small" effect="plain">{{ s.service }}</el-tag>
              <el-tag v-if="s.level" size="small" :type="levelTag(s.level)">{{ s.level }}</el-tag>
              <span v-if="s.method" class="trace-method">{{ s.method }}</span>
              <span v-if="s.span_id" class="trace-spanid">span: {{ s.span_id }}</span>
              <el-button link size="small" @click="showRaw(s)">原始日志</el-button>
            </div>
            <div class="trace-msg">{{ s.message || '（无消息内容）' }}</div>
          </div>
        </el-timeline-item>
      </el-timeline>
    </div>

    <div v-else-if="searched && !loading" class="trace-empty">
      <el-empty description="未找到该关联号的日志。请确认 ID 正确、关联字段匹配，或扩大时间范围。" />
    </div>

    <div class="trace-recent">
      <div class="trace-recent-hd">
        <h3>最近链路</h3>
        <el-button size="small" @click="loadRecent">刷新</el-button>
      </div>
      <el-table :data="recent" size="small" border max-height="360">
        <el-table-column prop="last_at" label="最近时间" width="190" />
        <el-table-column prop="service" label="服务" width="150">
          <template #default="{ row }">{{ row.service || '—' }}</template>
        </el-table-column>
        <el-table-column prop="trace_id" label="关联 ID" min-width="240">
          <template #default="{ row }">
            <el-button link size="small" class="trace-link-id" @click="chooseTrace(row.trace_id, row.field)">{{ row.trace_id }}</el-button>
          </template>
        </el-table-column>
        <el-table-column prop="message" label="摘要" min-width="300" />
      </el-table>
      <div v-if="!recent.length && configured" class="trace-no-recent">最近日志中未发现 traceId / requestId。请在 Java 应用中开启请求标识打印后重试。</div>
    </div>
    </template>

    <el-drawer v-model="rawOpen" title="原始日志" size="46%">
      <pre class="trace-raw-json">{{ JSON.stringify(rawRow, null, 2) }}</pre>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import {
  getLogStatus, getRecentTraces, getTraceByID, getServiceDependencies,
  type TraceItem, type TraceSpan, type ServiceDepResponse, type ServiceDepEdge,
} from '../api'

const route = useRoute()
const router = useRouter()
const configured = ref(false)
const traceId = ref((route.query.id as string) || '')
const linkField = ref((route.query.field as string) || 'auto')
const range = ref('24h')
const visibleSpans = computed(() => spans.value.slice(0, 100))
const fieldLabel = computed(() => ({
  auto: '关联 ID', trace_id: 'traceId', request_id: 'requestId',
}[linkField.value] || '关联 ID'))
const loading = ref(false)
const searched = ref(false)
const spans = ref<TraceSpan[]>([])
const recent = ref<TraceItem[]>([])
const rawOpen = ref(false)
const rawRow = ref<any>(null)

// ---- 服务依赖图 ----
const activeView = ref<'chain' | 'deps'>('chain')
const depsRange = ref('1h')
const depsMinCount = ref(1)
const depsLoading = ref(false)
const depsData = ref<ServiceDepResponse | null>(null)
const edgeStroke = '#888780'

// 分层布局：入度为 0 的节点放第 0 层，逐层向下；同层节点横向排列。
interface DepLayoutNode {
  name: string; label: string; x: number; y: number
  call_count: number; called_count: number; errors: number
  fill: string; stroke: string
}
interface DepLayoutEdge { path: string; stroke: string; width: number; opacity: number }
const depsView = computed(() => {
  const data = depsData.value
  const nodeW = 150, nodeH = 46, gapX = 90, gapY = 24
  if (!data || !data.nodes.length) {
    return { nodes: [] as DepLayoutNode[], edges: [] as DepLayoutEdge[], width: 800, height: 240, nodeW, nodeH }
  }
  // 计算层级（入度拓扑）
  const inDeg = new Map<string, number>()
  data.nodes.forEach(n => inDeg.set(n.name, 0))
  data.edges.forEach(e => inDeg.set(e.to, (inDeg.get(e.to) || 0) + 1))
  const layers = new Map<string, number>()
  data.nodes.forEach(n => {
    if ((inDeg.get(n.name) || 0) === 0) layers.set(n.name, 0)
  })
  // 沿边传播层级，最多迭代节点数次防环
  for (let iter = 0; iter < data.nodes.length; iter++) {
    let changed = false
    data.edges.forEach(e => {
      const parentLayer = layers.get(e.from)
      if (parentLayer === undefined) return
      const toLayer = layers.get(e.to)
      const want = parentLayer + 1
      if (toLayer === undefined || toLayer < want) {
        // 防止形成过深链：限制在节点数内
        if (want <= data.nodes.length) { layers.set(e.to, want); changed = true }
      }
    })
    if (!changed) break
  }
  data.nodes.forEach(n => { if (!layers.has(n.name)) layers.set(n.name, 0) })
  const byLayer = new Map<number, typeof data.nodes>()
  data.nodes.forEach(n => {
    const l = layers.get(n.name) || 0
    const arr = byLayer.get(l) || []
    arr.push(n)
    byLayer.set(l, arr)
  })
  const maxLayer = Math.max(...byLayer.keys())
  const maxPerLayer = Math.max(...Array.from(byLayer.values()).map(v => v.length))
  const width = (maxLayer + 1) * (nodeW + gapX) + 40
  const height = maxPerLayer * (nodeH + gapY) + 70
  const pos = new Map<string, { x: number; y: number; cy: number }>()
  byLayer.forEach((arr, l) => {
    arr.forEach((n, i) => {
      const x = 20 + l * (nodeW + gapX)
      const y = 40 + i * (nodeH + gapY)
      pos.set(n.name, { x, y, cy: y + nodeH / 2 })
    })
  })
  const nodes: DepLayoutNode[] = data.nodes.map(n => {
    const p = pos.get(n.name) || { x: 20, y: 40 }
    const hasErr = n.errors > 0
    return {
      name: n.name, label: n.name.length > 16 ? n.name.slice(0, 15) + '…' : n.name,
      x: p.x, y: p.y, call_count: n.call_count, called_count: n.called_count, errors: n.errors,
      fill: hasErr ? '#FCEBEB' : '#E1F5EE', stroke: hasErr ? '#A32D2D' : '#0F6E56',
    }
  })
  const maxCount = Math.max(1, ...data.edges.map(e => e.count))
  const edges: DepLayoutEdge[] = data.edges.map((e: ServiceDepEdge) => {
    const a = pos.get(e.from), b = pos.get(e.to)
    if (!a || !b) return null
    const x1 = a.x + nodeW, y1 = a.cy, x2 = b.x - 8, y2 = b.cy
    const midx = (x1 + x2) / 2
    const path = `M ${x1} ${y1} C ${midx} ${y1}, ${midx} ${y2}, ${x2} ${y2}`
    const hasErr = e.errors > 0
    return {
      path,
      stroke: hasErr ? '#A32D2D' : '#5F5E5A',
      width: 1 + (e.count / maxCount) * 2.5,
      opacity: hasErr ? 0.95 : 0.7,
    }
  }).filter(Boolean) as DepLayoutEdge[]
  return { nodes, edges, width, height, nodeW, nodeH }
})

function switchView(v: 'chain' | 'deps') {
  activeView.value = v
  if (v === 'deps' && !depsData.value) loadDeps()
}

async function loadDeps() {
  depsLoading.value = true
  try {
    const r = await getServiceDependencies({
      start: depsRange.value, field: linkField.value,
      min_count: depsMinCount.value, limit: 5000,
    })
    depsData.value = r.data
  } catch (e: any) {
    ElMessage.error('依赖图加载失败: ' + (e?.response?.data?.error || e.message))
    depsData.value = null
  } finally { depsLoading.value = false }
}

function levelTag(level: string) {
  const l = String(level).toLowerCase()
  if (l.includes('error') || l === 'fatal') return 'danger'
  if (l.includes('warn')) return 'warning'
  if (l.includes('info')) return 'success'
  return 'info'
}
function spanColor(level: string) {
  const l = String(level || '').toLowerCase()
  if (l.includes('error') || l === 'fatal') return '#ef4444'
  if (l.includes('warn')) return '#f59e0b'
  return '#7c3aed'
}
function firstAt() { return spans.value[0]?.time || '' }
function lastAt() { return spans.value[spans.value.length - 1]?.time || '' }
function showRaw(s: TraceSpan) { rawRow.value = s.raw; rawOpen.value = true }
function chooseTrace(id: string, f?: string) {
  if (f && f !== 'auto') linkField.value = f
  traceId.value = id
  router.replace({ path: '/trace-analysis', query: { id, field: linkField.value } })
  doQuery()
}
async function doQuery() {
  if (!configured.value) return
  if (!traceId.value.trim()) { ElMessage.warning('请输入关联 ID'); return }
  loading.value = true; searched.value = true
  try {
    const r = await getTraceByID(traceId.value.trim(), { start: range.value, field: linkField.value })
    spans.value = r.data.spans || []
  } catch (e: any) {
    ElMessage.error('链路查询失败: ' + (e?.response?.data?.error || e.message))
    spans.value = []
  } finally { loading.value = false }
}
async function loadRecent() {
  if (!configured.value) return
  try { recent.value = (await getRecentTraces({ start: range.value, field: linkField.value })).data.items || [] }
  catch { recent.value = [] }
}
onMounted(async () => {
  try { configured.value = (await getLogStatus()).data.configured } catch { configured.value = false }
  if (!configured.value) return
  await loadRecent()
  if (traceId.value) await doQuery()
})
</script>

<style scoped>
.trace-page { padding: 16px 20px; }
.trace-hd { display: flex; justify-content: space-between; align-items: center; margin-bottom: 12px; }
.trace-hd h2 { margin: 0; font-size: 19px; font-weight: 600; }
.trace-sub { margin: 3px 0 0; font-size: 12px; color: var(--text-tertiary); }
.trace-alert { margin-bottom: 12px; }
.trace-alert code { background: rgba(0,0,0,.06); padding: 1px 5px; border-radius: 3px; }
.trace-guide { font-size: 12px; line-height: 1.8; color: var(--text-secondary); }
.trace-link-id.el-button {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 13px;
  font-weight: 700;
  letter-spacing: .2px;
  color: var(--primary, #6d4bc4) !important;
}
.trace-bar { display: flex; gap: 8px; margin-bottom: 16px; }
.trace-summary { display: flex; gap: 14px; align-items: center; font-size: 12px; color: var(--text-secondary); margin-bottom: 14px; }
.trace-span { background: var(--bg-card); border: 1px solid var(--border); border-radius: 6px; padding: 10px 12px; }
.trace-span-hd { display: flex; gap: 8px; align-items: center; margin-bottom: 6px; }
.trace-method { font-family: monospace; font-size: 12px; color: var(--text-secondary); }
.trace-spanid { font-size: 11px; color: var(--text-tertiary); }
.trace-msg { font-family: monospace; font-size: 12px; white-space: pre-wrap; word-break: break-all; }
.trace-empty { padding: 20px 0; }
.trace-recent { margin-top: 24px; }
.trace-recent-hd { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.trace-recent-hd h3 { margin: 0; font-size: 15px; }
.trace-no-recent { font-size: 12px; color: var(--text-tertiary); padding-top: 8px; }
.trace-raw-json { font-size: 12px; white-space: pre-wrap; word-break: break-all; }
.trace-view-switch { display: flex; gap: 8px; align-items: center; margin-bottom: 14px; }
.trace-view-hint { font-size: 12px; color: var(--text-tertiary); margin-left: 6px; }
.deps-toolbar { display: flex; gap: 8px; align-items: center; margin-bottom: 14px; flex-wrap: wrap; }
.deps-stat { font-size: 12px; color: var(--text-secondary); margin-left: 6px; }
.deps-loading { padding: 32px 12px; text-align: center; font-size: 13px; color: var(--text-tertiary); border: 1px dashed var(--border); border-radius: 6px; }
.deps-chart-wrap { background: var(--bg-card); border: 1px solid var(--border); border-radius: 8px; padding: 12px; overflow-x: auto; }
.deps-svg { width: 100%; min-width: 640px; height: auto; }
.deps-node-name { font-size: 12px; font-weight: 600; fill: var(--text-primary); }
.deps-node-sub { font-size: 10px; fill: var(--text-secondary); }
.deps-legend { display: flex; gap: 16px; align-items: center; margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--border); font-size: 12px; color: var(--text-secondary); flex-wrap: wrap; }
.dep-line { display: inline-block; width: 22px; height: 2px; vertical-align: middle; margin-right: 5px; }
.dep-line.normal { background: #5F5E5A; }
.dep-line.err { background: #A32D2D; }
.deps-note { color: var(--text-tertiary); }
.deps-table-wrap { margin-top: 20px; }
.deps-table-wrap h4 { margin: 0 0 8px; font-size: 14px; }
</style>
