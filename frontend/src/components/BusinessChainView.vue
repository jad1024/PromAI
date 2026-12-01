<template>
  <div class="chain">
    <div class="bt-head">
      <div>
        <div class="bt-title">
          {{ title }}
          <span v-if="badge" class="bt-badge">{{ badge }}</span>
        </div>
        <div class="bt-meta">{{ displayMeta }}</div>
      </div>
      <label class="bt-only"><input type="checkbox" v-model="onlyBad" /> 仅看异常</label>
    </div>

    <div class="bt-kpis">
      <div v-for="m in kpis" :key="m.k" class="bt-mt">
        <div class="bt-k">{{ m.k }}</div>
        <div class="bt-v num">{{ m.v }}</div>
        <div class="bt-s"><span v-if="m.chip" class="bt-chip" :class="m.cls">{{ m.chip }}</span><span v-else>{{ m.s }}</span></div>
      </div>
    </div>

    <div class="bt-grid">
      <!-- ① 公网流量 -->
      <section class="bt-col">
        <div class="bt-ct">
          <span class="bt-n">公网出入网流量 <span class="bt-idx">①</span></span>
          <span v-if="trafficMode === 'real'" class="bt-src bt-src-real">CES 实时</span>
        </div>

        <!-- 公网入口 EIP：真实模式取 ELB 绑定的公网 IP，无资源时明确标注 -->
        <!-- 注意：EIP 信息是单个 IP 的规格；下方大数值是项目全部 ELB 的 CES 汇总，两者口径不同，分组标注避免误读 -->
        <div class="bt-eip">
          <span class="bt-eip-ico">◉</span>
          <div class="bt-eip-main">
            <div class="bt-eip-label">公网入口 · EIP（单个 IP 规格）</div>
            <div class="bt-eip-ip num">{{ displayEip }}</div>
          </div>
          <span class="bt-eip-bw num" title="该 EIP 的带宽规格，非下方全部 ELB 汇总流量的上限">上限 {{ displayBandwidth }}</span>
        </div>
        <div class="bt-total-hint">以下带宽为<b>项目全部 ELB 汇总</b>（非上方单个 EIP 的流量）</div>

        <template v-if="trafficMode === 'empty'">
          <div class="bt-no-data">
            <div class="bt-nd-title">暂无监控数据</div>
            <div class="bt-nd-reason">{{ traffic?.reason || '请确认 IAM 只读权限与资源可见范围' }}</div>
            <div class="bt-nd-hint">流量曲线需华为云 CES 提供 SYS.ELB 网络流入/流出速率指标</div>
          </div>
        </template>
        <template v-else>
          <!-- 出网 / 入网 双大数值卡 -->
          <div class="bt-tcards">
            <div class="bt-tcard out">
              <div class="bt-tc-label"><i class="bt-tc-dot"></i>出网 <span class="bt-tc-dir">↑</span></div>
              <div class="bt-tc-val num">{{ displayTrafficOut }}</div>
              <div class="bt-tc-sub">峰值 {{ peakOut }}</div>
            </div>
            <div class="bt-tcard in">
              <div class="bt-tc-label"><i class="bt-tc-dot"></i>入网 <span class="bt-tc-dir">↓</span></div>
              <div class="bt-tc-val num">{{ displayTrafficIn }}</div>
              <div class="bt-tc-sub">峰值 {{ peakIn }}</div>
            </div>
          </div>

          <!-- ELB 带宽 + 使用率 + 所选基准环比 -->
          <div v-if="activeElb" class="bt-elbflow">
            <div class="bt-ef-head">
              <span>ELB 实时带宽 · {{ compareLabel }}</span>
              <b>{{ activeElb.name || activeElb.id }}</b>
            </div>
            <div class="bt-ef-row">
              <span class="bt-ef-k in">↓ 入网</span>
              <span class="bt-ef-v">{{ fmtMbps(elbMbps('in')) }}</span>
              <span class="bt-ef-usage" :class="usageClass(usageOf('in'))">使用率 {{ fmtUsage(usageOf('in')) }}</span>
              <span class="bt-ef-chg" :class="changeClass(activeElb.inChange)">{{ changeText(activeElb.inChange) }}</span>
            </div>
            <div class="bt-ef-row">
              <span class="bt-ef-k out">↑ 出网</span>
              <span class="bt-ef-v">{{ fmtMbps(elbMbps('out')) }}</span>
              <span class="bt-ef-usage" :class="usageClass(usageOf('out'))">使用率 {{ fmtUsage(usageOf('out')) }}</span>
              <span class="bt-ef-chg" :class="changeClass(activeElb.outChange)">{{ changeText(activeElb.outChange) }}</span>
            </div>
            <div class="bt-ef-split">入网 · 内 {{ fmtMbps(bpsToMbps(activeElb.privateInBps)) }} / 公 {{ fmtMbps(bpsToMbps(activeElb.publicInBps)) }}（公使用率 {{ fmtUsage(usageFrom(activeElb.publicInUsage, bpsToMbps(activeElb.publicInBps))) }}）</div>
            <div v-if="(activeElb.bandwidthMbps || 0) <= 0" class="bt-ef-note">带宽规格未上报，使用率按估算基准计算</div>
            <div v-else-if="!activeElb.publicAvailable" class="bt-ef-note">公网指标暂无数据，内外网拆分不可用</div>
          </div>

          <div class="bt-chart">
            <svg viewBox="0 0 260 132" width="100%" style="display:block">
              <defs>
                <linearGradient id="btOutFill" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stop-color="#2f6fed" stop-opacity=".26" />
                  <stop offset="100%" stop-color="#2f6fed" stop-opacity="0" />
                </linearGradient>
              </defs>
              <line v-for="y in [12, 44, 76, 108]" :key="y" x1="30" :y1="y" x2="256" :y2="y"
                :stroke="cBorder" stroke-width="1" stroke-dasharray="3 4" />
              <text x="26" y="15" font-size="8" :fill="cQuat" text-anchor="end">{{ axisTop }}</text>
              <text x="26" y="47" font-size="8" :fill="cQuat" text-anchor="end">{{ axisMid1 }}</text>
              <text x="26" y="79" font-size="8" :fill="cQuat" text-anchor="end">{{ axisMid2 }}</text>
              <text x="26" y="111" font-size="8" :fill="cQuat" text-anchor="end">0</text>
              <polygon :points="fillPointsOut" fill="url(#btOutFill)" />
              <polyline :points="displayPointsOut" fill="none" :stroke="cBlue" stroke-width="2.2"
                stroke-linejoin="round" stroke-linecap="round" />
              <polyline :points="displayPointsIn" fill="none" :stroke="cCyan" stroke-width="1.8"
                stroke-dasharray="5 3" stroke-linejoin="round" stroke-linecap="round" />
              <circle :cx="lastOutX" :cy="lastOutY" r="3" :fill="cBlue" />
              <circle :cx="lastInX" :cy="lastInY" r="2.5" :fill="cCyan" />
              <text x="30" y="127" font-size="8" :fill="cQuat">{{ displayTime0 }}</text>
              <text x="143" y="127" font-size="8" :fill="cQuat" text-anchor="middle">{{ displayTime1 }}</text>
              <text x="256" y="127" font-size="8" :fill="cQuat" text-anchor="end">{{ displayTime2 }}</text>
            </svg>
          </div>
          <div class="bt-legend">
            <span class="bt-lg"><i class="bt-lg-line out"></i>出网</span>
            <span class="bt-lg"><i class="bt-lg-line in"></i>入网</span>
            <span class="bt-lg-range">{{ trafficMode === 'real' ? '最近 1 小时' : '22:00 采样' }}</span>
          </div>
        </template>
        <div class="bt-foot">{{ displayTrafficNote }}</div>
      </section>

      <!-- 左连线：公网 → ELB（入向流量） -->
      <div class="bt-flow">
        <div class="bt-flow-label">公网 → ELB</div>
        <div class="bt-flow-pill in">
          <span class="bt-flow-k">入向</span>
          <b class="bt-flow-v num">{{ displayFlowIn }}</b>
        </div>
        <svg class="bt-flow-svg" viewBox="0 0 88 150" preserveAspectRatio="none">
          <line class="bt-dash" x1="0" y1="30" x2="86" y2="34" :stroke="cBlue" stroke-width="1.5" />
          <line class="bt-dash" x1="0" y1="75" x2="86" y2="75" :stroke="cBlue" stroke-width="1.5" />
          <line class="bt-dash" x1="0" y1="120" x2="86" y2="116" :stroke="cBlue" stroke-width="1.5" />
          <path d="M78 71 L86 75 L78 79" fill="none" :stroke="cBlue" stroke-width="1.8" />
        </svg>
        <div class="bt-flow-sub">请求流入</div>
      </div>

      <!-- ② ELB 监听器：一个监听器 = 一个后端组 = 一组真实后端主机（一一对应） -->
      <section class="bt-col">
        <div class="bt-ct"><span class="bt-n">{{ aggregate ? 'ELB · 监听器 CES 指标' : 'ELB · 监听器 ↔ 后端组' }} <span class="bt-idx">②</span></span><span class="bt-tag">{{ elbTag }}</span></div>
        <div class="bt-hint">{{ aggregate ? '每个监听器一行真实 CES 指标；右栏默认展示该 ELB 全部后端主机，点击可过滤' : '点击监听器，右栏只显示该监听器后端组里真实绑定的主机' }}</div>

        <template v-for="l in listeners" :key="l.key">
          <div class="bt-ls" :class="{ on: selectedLink === l.key }" @click="pickLink(l)">
            <span class="bt-dot" :class="l.status === 'ok' ? 'g' : 'r'"></span>
            <div class="bt-ls-main">
              <div class="bt-lname">{{ l.name }}</div>
              <div class="bt-lsub">{{ l.sub }}</div>
              <!-- 每个监听器独立的入网 / 出网（CES lbaas_* 双维度） -->
              <div class="bt-lio" :class="{ none: trafficMode === 'empty' }">
                <span class="bt-lio-item in">
                  <i class="bt-lio-arr">↓</i><span class="bt-lio-k">入网</span><b class="bt-lio-v num">{{ listenerIn(l) }}</b>
                </span>
                <span class="bt-lio-item out">
                  <i class="bt-lio-arr">↑</i><span class="bt-lio-k">出网</span><b class="bt-lio-v num">{{ listenerOut(l) }}</b>
                </span>
              </div>
              <div class="bt-ltraffic" :class="{ none: trafficMode === 'empty' }">
                <span class="bt-lt-ico">⇅</span>{{ l.traffic || '— 暂无流量数据' }}
              </div>
            </div>
            <span class="bt-chip" :class="l.status">{{ l.chip }}</span>
          </div>
          <div class="bt-link" :class="{ hot: l.status !== 'ok' }">
            后端组 <b>{{ l.poolName || '—' }}</b> · {{ l.link }}
            <span v-if="(l.memberIds || []).length" class="bt-member">绑定 {{ (l.memberIds || []).length }} 台主机</span>
          </div>
        </template>

        <!-- 各监听器入/出网合计 -->
        <div class="bt-lio-sum">
          <span class="bt-lio-sum-t">监听器合计</span>
          <span class="bt-lio-sum-v in">↓ {{ sumInText }}</span>
          <span class="bt-lio-sum-v out">↑ {{ sumOutText }}</span>
          <span class="bt-lio-sum-eq">{{ trafficMode === 'empty' ? '— 暂无数据' : 'CES 实时' }}</span>
        </div>

        <div class="bt-foot">弹性伸缩（AS）与 ELB 是绑定关系而非父子层级，已移到独立页面查看</div>
      </section>

      <!-- 右连线：ELB → 后端（出向流量） -->
      <div class="bt-flow">
        <div class="bt-flow-label">ELB → 后端</div>
        <div class="bt-flow-pill out">
          <span class="bt-flow-k">出向</span>
          <b class="bt-flow-v num">{{ displayFlowOut }}</b>
        </div>
        <svg class="bt-flow-svg" viewBox="0 0 88 150" preserveAspectRatio="none">
          <line class="bt-dash" x1="2" y1="30" x2="88" y2="26" :stroke="cCyan" stroke-width="1.5" />
          <line class="bt-dash" x1="2" y1="75" x2="88" y2="75" :stroke="cCyan" stroke-width="1.5" />
          <line class="bt-dash" x1="2" y1="120" x2="88" y2="124" :stroke="cCyan" stroke-width="1.5" />
          <path d="M80 71 L88 75 L80 79" fill="none" :stroke="cCyan" stroke-width="1.8" />
        </svg>
        <div class="bt-flow-sub">响应 / 转发</div>
      </div>

      <!-- ③ 后端主机：仅显示当前选中监听器后端组里真实绑定的成员 -->
      <section class="bt-col bt-hosts">
        <div class="bt-ct"><span class="bt-n">后端主机 · CPU / 内存 <span class="bt-idx">③</span></span><span class="bt-pin">异常置顶</span></div>
        <div class="bt-bind">
          <span class="bt-bind-k">{{ aggregate && !activeListener ? 'ELB 全部后端' : '当前对应' }}</span>
          <b class="bt-bind-v">{{ activeListener?.name || (aggregate ? '全部监听器' : '—') }}</b>
          <span class="bt-bind-n">{{ visibleHosts.length }} 台</span>
        </div>
        <div class="bt-hd"><span>主机 / 私有地址</span><span>CPU</span><span>内存</span><span style="text-align:right">状态</span></div>
        <div class="bt-hostlist">
          <div v-for="h in visibleHosts" :key="(h.listenerKey || '') + '|' + h.key" class="bt-hr"
            :class="{ abn: h.status !== 'ok' }">
            <div>
              <div class="bt-hn">{{ h.name }}</div>
              <div class="bt-role">{{ h.address ? h.address + (h.port ? ':' + h.port : '') : '私有地址未上报' }}</div>
            </div>
            <div class="bt-pc"><span class="bt-bar"><i :class="barClass(h.cpu)" :style="{ width: pct(h.cpu) }"></i></span><span class="num">{{ h.cpu < 0 ? '—' : h.cpu + '%' }}</span></div>
            <div class="bt-pc"><span class="bt-bar"><i :class="barClass(h.mem)" :style="{ width: pct(h.mem) }"></i></span><span class="num">{{ h.mem < 0 ? '—' : h.mem + '%' }}</span></div>
            <div class="bt-st" :class="h.status">{{ statusText(h.status) }}</div>
          </div>
          <div v-if="!visibleHosts.length" class="bt-empty">{{ aggregate ? '该 ELB 暂无可展示的后端主机' : '该监听器后端组暂无可展示的主机' }}</div>
        </div>
      </section>
    </div>

    <div class="bt-note">
      <span>① <b>公网出入网流量：</b>大数值/曲线为项目全部 ELB 的 CES 汇总；EIP 行为单个 IP 规格，二者口径不同</span>
      <span>② <b>监听器：</b>真实 CES 独立入/出网（lbaas 双维度），点击切换右栏对应后端组</span>
      <span>③ <b>后端主机：</b>{{ aggregate ? '默认展示该 ELB 全部后端真实成员，点击监听器可过滤' : '仅显示该监听器后端组绑定的真实成员' }}，异常自动置顶标红</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import type { ChainKpi, ChainListener, ChainHost, ChainStatus, ChainViewData, ChainTraffic, ChainELBMetric, TrafficPoint } from '../types/chain'
import { statusByChange, statusByUsage, effectiveUsagePct, DEFAULT_THRESHOLDS, type AlertThresholds } from '../utils/thresholds'

const props = withDefaults(defineProps<{
  kpis: ChainKpi[]
  listeners: ChainListener[]
  hosts: ChainHost[]
  // aggregate=true：从 ELB 直接进入，右栏默认展示该 ELB 全部后端主机而非单个监听器。
  aggregate?: boolean
  thresholds?: AlertThresholds
  compareLabel?: string // 流量环比基准文案（昨日同期 / 上周同日）
  editable?: boolean
  title?: string
  meta?: string
  badge?: string
  elbTag?: string
  trafficNote?: string
  trafficOut?: string
  trafficIn?: string
  peakOut?: string
  peakIn?: string
  pointsOut?: string
  pointsIn?: string
  time0?: string
  time1?: string
  time2?: string
  eip?: string
  bandwidth?: string
  flowIn?: string
  flowOut?: string
  trafficMode?: ChainViewData['trafficMode']
  traffic?: ChainTraffic
}>(), {
  editable: false,
  aggregate: false,
  compareLabel: '上周同日',
  title: '业务透视 · 全链路监控',
  meta: '异常节点自动置顶标红 · 点击监听器高亮链路',
  badge: '',
  elbTag: '',
  trafficNote: '触发方式：公网总流量 / 并发量（替代单机 CPU 80% 阈值，消除采集周期延迟）',
  trafficOut: '—',
  trafficIn: '—',
  peakOut: '—',
  peakIn: '—',
  // 新坐标系 viewBox 260x132：绘图区 x=30..256，y=12..108
  // 曲线/时间/公网信息由 CES 时序派生，空态显示 —。
  pointsOut: '',
  pointsIn: '',
  time0: '—',
  time1: '—',
  time2: '—',
  eip: '—',
  bandwidth: '—',
  flowIn: '—',
  flowOut: '—',
})

const cBorder = '#e3e6eb'; const cBlue = '#2f6fed'; const cCyan = '#12a5a5'
const cQuat = '#b6bcc8'

const activeElb = computed<ChainELBMetric | undefined>(() => {
  const elbs = props.traffic?.elbs || []
  const id = props.listeners.find(l => l.key === selectedLink.value)?.elbId
    || props.listeners.find(l => l.elbId)?.elbId
  return (id && elbs.find(e => e.id === id)) || elbs[0]
})
function fmtFlowBps(v?: number): string {
  if (v === undefined || !Number.isFinite(v)) return '—'
  if (v >= 1024 * 1024) return (v / (1024 * 1024)).toFixed(1) + ' MB/s'
  if (v >= 1024) return (v / 1024).toFixed(1) + ' KB/s'
  return v.toFixed(0) + ' B/s'
}
function bpsToMbps(v?: number): number | undefined {
  return v === undefined || !Number.isFinite(v) ? undefined : v * 8 / 1e6
}
function fmtMbps(v?: number): string {
  return v === undefined || !Number.isFinite(v) ? '—' : v.toFixed(1) + ' Mbit/s'
}
// 带宽值优先用后端 in_mbps/out_mbps，回退从 Byte/s 换算。
function elbMbps(which: 'in' | 'out'): number | undefined {
  const e = activeElb.value
  if (!e) return undefined
  const direct = which === 'in' ? e.inMbps : e.outMbps
  const bps = which === 'in' ? e.inBps : e.outBps
  return direct !== undefined ? direct : bpsToMbps(bps)
}
function usageFrom(reported: number | undefined, mbps: number | undefined): number {
  const t = props.thresholds || DEFAULT_THRESHOLDS
  return effectiveUsagePct(reported, mbps, t.defaultBandwidthMbps)
}
function usageOf(which: 'in' | 'out'): number {
  const e = activeElb.value
  if (!e) return -1
  const reported = which === 'in' ? e.inUsagePct : e.outUsagePct
  return usageFrom(reported, elbMbps(which))
}
function fmtUsage(v: number): string {
  return !Number.isFinite(v) || v < 0 ? '—' : v.toFixed(0) + '%'
}
function usageClass(v: number): string {
  if (!Number.isFinite(v) || v < 0) return 'na'
  const t = props.thresholds || DEFAULT_THRESHOLDS
  return statusByUsage(v, t.usageWarn, t.usageCrit)
}
function changeText(v?: number | null): string {
  if (v === undefined || v === null || !Number.isFinite(v)) return '—'
  return `${v > 0 ? '+' : ''}${v.toFixed(0)}%`
}
function changeClass(v?: number | null): string {
  const t = props.thresholds || DEFAULT_THRESHOLDS
  const s = statusByChange(v, t.changeWarn, t.changeCrit)
  return s === 'ok' ? 'flat' : s
}

const onlyBad = ref(false)
const selectedLink = ref('')
const clock = ref(new Date().toLocaleString('zh-CN', { hour12: false }))
let timer: ReturnType<typeof setInterval> | undefined

// 聚合模式（从 ELB 进入）：默认不选中任何监听器，右栏展示该 ELB 全部后端主机。
// 非聚合模式仍默认选中第一个监听器，保证「监听器 ↔ 后端组」一一对应。
watch(() => [props.listeners, props.aggregate] as const, ([ls, agg]) => {
  if (agg || !ls.length || selectedLink.value === 'empty') { selectedLink.value = ''; return }
  if (!ls.some(l => l.key === selectedLink.value)) selectedLink.value = ls[0]?.key || ''
}, { immediate: true })

const activeListener = computed(() => props.listeners.find(l => l.key === selectedLink.value))

const displayMeta = computed(() => props.meta.replace('{time}', clock.value))

// ---- 流量展示：real 用 CES 时序，empty 显示空态（组件不再内置任何演示数值）----
const isRealTraffic = computed(() => props.trafficMode === 'real' && !!props.traffic?.hasData)

// Byte/s → 自适应比特率文本（华为云 m7/m8_in/out_Bps 单位为 Byte/s）。
function fmtBps(bytePerSec: number): string {
  if (!Number.isFinite(bytePerSec) || bytePerSec < 0) return '—'
  const bps = bytePerSec * 8
  if (bps >= 1e9) return (bps / 1e9).toFixed(2) + ' Gbps'
  if (bps >= 1e6) return (bps / 1e6).toFixed(1) + ' Mbps'
  if (bps >= 1e3) return (bps / 1e3).toFixed(1) + ' Kbps'
  return Math.round(bps) + ' bps'
}

// ---- 每个监听器独立的入网 / 出网 ----
// 真实模式：CES lbaas_listener_id 维度的 m7/m8（Byte/s）→ fmtBps。
// 空态：明确显示 —，不编造分摊值。
function listenerIn(l: ChainListener): string {
  if (props.trafficMode === 'empty') return '—'
  if (isRealTraffic.value) return l.inBps === undefined ? '—' : fmtBps(l.inBps)
  return l.trafficIn || (l.inBps !== undefined ? fmtBps(l.inBps) : '—')
}
function listenerOut(l: ChainListener): string {
  if (props.trafficMode === 'empty') return '—'
  if (isRealTraffic.value) return l.outBps === undefined ? '—' : fmtBps(l.outBps)
  return l.trafficOut || (l.outBps !== undefined ? fmtBps(l.outBps) : '—')
}
const sumInBps = computed(() => props.listeners.reduce((s, l) => s + (l.inBps || 0), 0))
const sumOutBps = computed(() => props.listeners.reduce((s, l) => s + (l.outBps || 0), 0))
const sumInText = computed(() => props.trafficMode === 'empty' || sumInBps.value === 0 ? '—' : fmtBps(sumInBps.value))
const sumOutText = computed(() => props.trafficMode === 'empty' || sumOutBps.value === 0 ? '—' : fmtBps(sumOutBps.value))

// 把时序点映射到 SVG viewBox(260x132) 的折线：x 30..256，y 按最大值归一化到 108..12。
function seriesToPoints(series: TrafficPoint[], maxV: number): string {
  if (!series.length) return ''
  const n = series.length
  const cap = maxV > 0 ? maxV : 1
  return series.map((p, i) => {
    const x = n === 1 ? 30 : 30 + (i / (n - 1)) * 226
    const y = 108 - (Math.max(0, p.v) / cap) * 96
    return `${x.toFixed(1)},${y.toFixed(1)}`
  }).join(' ')
}

// 点串解析（供渐变填充区与端点圆点使用）。
function parsePoints(s: string): Array<[number, number]> {
  return s.trim().split(/\s+/).filter(Boolean).map(p => {
    const [x, y] = p.split(',').map(Number)
    return [x || 0, y || 0] as [number, number]
  })
}

// Y 轴刻度：把 Byte/s 换算成比特率后给出三档短标签。
function fmtAxis(bytePerSec: number): string {
  if (!Number.isFinite(bytePerSec) || bytePerSec <= 0) return '—'
  const bps = bytePerSec * 8
  if (bps >= 1e9) return (bps / 1e9).toFixed(1) + 'G'
  if (bps >= 1e6) return Math.round(bps / 1e6) + 'M'
  if (bps >= 1e3) return Math.round(bps / 1e3) + 'K'
  return String(Math.round(bps))
}

const trafficMax = computed(() => {
  const all = [...(props.traffic?.inSeries || []), ...(props.traffic?.outSeries || [])]
  return all.reduce((m, p) => Math.max(m, p.v), 0)
})

const displayPointsOut = computed(() =>
  isRealTraffic.value ? seriesToPoints(props.traffic!.outSeries, trafficMax.value) : props.pointsOut,
)
const displayPointsIn = computed(() =>
  isRealTraffic.value ? seriesToPoints(props.traffic!.inSeries, trafficMax.value) : props.pointsIn,
)
const displayTrafficOut = computed(() =>
  isRealTraffic.value ? fmtBps(props.traffic!.outCurrent) : props.trafficOut,
)
const displayTrafficIn = computed(() =>
  isRealTraffic.value ? fmtBps(props.traffic!.inCurrent) : props.trafficIn,
)

function fmtTime(ms: number): string {
  if (!ms) return '—'
  return new Date(ms).toLocaleTimeString('zh-CN', { hour12: false, hour: '2-digit', minute: '2-digit' })
}
const displayTime0 = computed(() => isRealTraffic.value ? fmtTime(props.traffic!.outSeries[0]?.t ?? props.traffic!.from ?? 0) : props.time0)
const displayTime1 = computed(() => isRealTraffic.value ? fmtTime(props.traffic!.outSeries[Math.floor((props.traffic!.outSeries.length || 1) / 2)]?.t ?? 0) : props.time1)
const displayTime2 = computed(() => isRealTraffic.value ? fmtTime(props.traffic!.outSeries[(props.traffic!.outSeries.length || 1) - 1]?.t ?? props.traffic!.to ?? 0) : props.time2)
const displayTrafficNote = computed(() => {
  if (props.trafficMode === 'empty') return '数据来源：华为云 CES（SYS.ELB）· 当前无数据'
  if (isRealTraffic.value) return `数据来源：华为云 CES · 最近 1 小时 · 5 分钟粒度 · ${props.traffic!.elbCount} 个 ELB`
  return props.trafficNote
})

// ---- 公网入口 EIP / ELB 左右两侧流量 ----
const displayEip = computed(() => {
  if (props.trafficMode === 'empty') return '—'
  if (isRealTraffic.value) return props.traffic?.eip || '未绑定公网 IP'
  return props.eip
})
const displayBandwidth = computed(() => {
  if (props.trafficMode === 'empty') return '无 ELB 资源'
  if (isRealTraffic.value) return props.traffic?.bandwidth || '带宽未上报'
  return props.bandwidth
})
const displayFlowIn = computed(() => {
  if (props.trafficMode === 'empty') return '—'
  if (isRealTraffic.value) return fmtBps(props.traffic!.inCurrent)
  return props.flowIn
})
const displayFlowOut = computed(() => {
  if (props.trafficMode === 'empty') return '—'
  if (isRealTraffic.value) return fmtBps(props.traffic!.outCurrent)
  return props.flowOut
})

// ---- 曲线填充区 / 端点 / 峰值 / Y 轴刻度 ----
const outCoords = computed(() => parsePoints(displayPointsOut.value))
const inCoords = computed(() => parsePoints(displayPointsIn.value))
const lastOf = (c: Array<[number, number]>, dx: number, dy: number): [number, number] =>
  c.length ? c[c.length - 1] : [dx, dy]
const lastOut = computed(() => lastOf(outCoords.value, 256, 16))
const lastIn = computed(() => lastOf(inCoords.value, 256, 62))
const lastOutX = computed(() => lastOut.value[0])
const lastOutY = computed(() => lastOut.value[1])
const lastInX = computed(() => lastIn.value[0])
const lastInY = computed(() => lastIn.value[1])
const fillPointsOut = computed(() => {
  const c = outCoords.value
  if (!c.length) return ''
  return `${c.map(p => `${p[0]},${p[1]}`).join(' ')} ${c[c.length - 1][0]},108 ${c[0][0]},108`
})

const peakOf = (s: TrafficPoint[]) => s.reduce((m, p) => Math.max(m, p.v), 0)
const peakOut = computed(() => isRealTraffic.value
  ? fmtBps(peakOf(props.traffic!.outSeries || [])) : props.peakOut)
const peakIn = computed(() => isRealTraffic.value
  ? fmtBps(peakOf(props.traffic!.inSeries || [])) : props.peakIn)

const axisTop = computed(() => isRealTraffic.value ? fmtAxis(trafficMax.value) : '1.5G')
const axisMid1 = computed(() => isRealTraffic.value ? fmtAxis(trafficMax.value * 2 / 3) : '1.0G')
const axisMid2 = computed(() => isRealTraffic.value ? fmtAxis(trafficMax.value / 3) : '0.5G')

// 右栏只显示当前监听器后端组里真实绑定的主机；未选中时显示全部（兜底）。
const visibleHosts = computed(() => {
  const l = activeListener.value
  const scoped = l ? props.hosts.filter(h => h.listenerKey === l.key) : props.hosts
  const base = scoped.length ? scoped : props.hosts
  return onlyBad.value ? base.filter(h => h.status !== 'ok') : base
})

function pickLink(l: ChainListener) {
  selectedLink.value = l.key
}
function pct(v: number) { return Math.min(100, Math.max(0, v < 0 ? 4 : v)) + '%' }
function barClass(v: number) { return v < 0 ? '' : v >= 90 ? 'r' : v >= 75 ? 'w' : '' }
function statusText(s: ChainStatus) { return s === 'crit' ? '异常' : s === 'warn' ? '高负载' : '正常' }

onMounted(() => {
  timer = setInterval(() => { clock.value = new Date().toLocaleString('zh-CN', { hour12: false }) }, 10000)
})
onUnmounted(() => { if (timer) clearInterval(timer) })
</script>

<style scoped>
.chain { --c-text:#1f2329; --c-sub:#565b66; --c-tert:#8a919e; --c-quat:#b6bcc8; --c-border:#e3e6eb; --c-surface:#fff; --c-muted:#f4f5f7; --c-danger:#e5484d; --c-positive:#30a46c; --c-warning:#f5a524; --c-accent:#2f6fed; color:var(--c-text); }
.num{font-variant-numeric:tabular-nums}
.bt-head{display:flex;justify-content:space-between;align-items:flex-end;gap:16px;margin-bottom:12px}
.bt-title{font-size:17px;font-weight:500;line-height:24px}
.bt-badge{font-size:11px;color:#b88230;background:#fdf6ec;padding:1px 6px;border-radius:6px;font-weight:400}
.bt-meta{font-size:12px;color:var(--c-tert);margin-top:2px}
.bt-only{display:flex;align-items:center;gap:6px;font-size:13px;color:var(--c-sub);cursor:pointer;white-space:nowrap}
.bt-only input{accent-color:var(--c-text);width:14px;height:14px;margin:0}
.bt-kpis{display:grid;grid-template-columns:repeat(4,1fr);gap:8px;margin-bottom:12px}
.bt-mt{border:1px solid var(--c-border);border-radius:10px;padding:10px 12px;background:var(--c-surface)}
.bt-k{font-size:12px;color:var(--c-tert)}
.bt-v{font-size:22px;font-weight:500;margin-top:2px}
.bt-s{font-size:12px;margin-top:2px;color:var(--c-tert)}
.bt-chip{font-size:11px;padding:1px 6px;border-radius:6px;white-space:nowrap}
.bt-chip.warn{background:rgba(245,165,36,.14);color:var(--c-warning)}
.bt-chip.bad{background:rgba(229,72,77,.12);color:var(--c-danger)}
.bt-chip.ok{background:rgba(48,164,108,.12);color:var(--c-positive)}
.bt-grid{display:grid;grid-template-columns:minmax(238px,1.05fr) 98px minmax(300px,1.3fr) 98px minmax(252px,1fr);gap:0;align-items:stretch}
.bt-col{border:1px solid var(--c-border);border-radius:12px;background:var(--c-surface);padding:12px;display:flex;flex-direction:column;gap:8px;min-width:0}
.bt-ct{display:flex;justify-content:space-between;align-items:center;gap:8px}
.bt-n{font-size:14px;font-weight:500}
.bt-idx,.bt-quat{color:var(--c-quat)}
.bt-tag{font-size:12px;color:var(--c-tert)}
.bt-src{font-size:11px;padding:1px 6px;border-radius:6px;white-space:nowrap}
.bt-src-real{background:rgba(48,164,108,.12);color:var(--c-positive)}
/* 公网入口 EIP */
.bt-eip{display:flex;align-items:center;gap:8px;border:1px solid var(--c-border);border-radius:8px;padding:7px 9px;background:linear-gradient(100deg,#f2f6ff,#fbfcff)}
.bt-eip-ico{width:24px;height:24px;flex:none;border-radius:50%;display:flex;align-items:center;justify-content:center;background:rgba(47,111,237,.12);color:var(--c-accent);font-size:13px}
.bt-eip-main{flex:1;min-width:0}
.bt-eip-label{font-size:10px;color:var(--c-tert);line-height:14px}
.bt-eip-ip{font-size:14px;font-weight:600;line-height:18px;color:#1f2329;letter-spacing:.2px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.bt-eip-bw{font-size:10px;color:var(--c-accent);background:rgba(47,111,237,.09);border-radius:5px;padding:2px 5px;white-space:nowrap}
.bt-total-hint{font-size:10px;line-height:15px;color:#8a6d3b;background:#fdf7e8;border:1px solid #f3e4ba;border-radius:6px;padding:4px 7px}
.bt-total-hint b{font-weight:600;color:#7a5c25}
/* 出网/入网双数值卡 */
.bt-tcards{display:grid;grid-template-columns:1fr 1fr;gap:6px}
.bt-elbflow{border:1px solid #e4ecf8;background:#f7faff;border-radius:8px;padding:7px 9px;margin:7px 0}
.bt-ef-head{display:flex;justify-content:space-between;gap:8px;font-size:10px;color:#7a8190;margin-bottom:5px}
.bt-ef-head b{color:#1f2329;font-weight:600;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.bt-ef-row{display:flex;align-items:center;flex-wrap:wrap;gap:3px 6px;font-size:10px;line-height:16px}
.bt-ef-row>*{flex-shrink:0}
.bt-ef-k{font-weight:600;white-space:nowrap}
.bt-ef-k.in{color:#0e8f8f}
.bt-ef-k.out{color:#2f6fed}
.bt-ef-v{color:#5c6470;font-variant-numeric:tabular-nums;white-space:nowrap}
.bt-ef-usage{padding:0 5px;border-radius:4px;font-size:10px;font-variant-numeric:tabular-nums;white-space:nowrap}
.bt-ef-usage.ok{background:#e8f5ee;color:#0e8f5a}
.bt-ef-usage.warn{background:#fdf4e4;color:#c8871a}
.bt-ef-usage.crit{background:#fdece9;color:#e5484d}
.bt-ef-usage.na{background:#eef1f5;color:#9aa1ae}
.bt-ef-split{color:#9aa1ae;font-size:9px;font-variant-numeric:tabular-nums;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;margin-top:2px}
.bt-ef-chg{margin-left:auto;padding:0 5px;border-radius:4px;font-weight:600;font-variant-numeric:tabular-nums;white-space:nowrap}
.bt-ef-chg.flat{background:#eef1f5;color:#7a8190}
.bt-ef-chg.warn{background:#fdf4e4;color:#c8871a}
.bt-ef-chg.crit{background:#fdece9;color:#e5484d}
.bt-ef-note{font-size:9px;color:#a08a6a;margin-top:3px}
.bt-tcard{border:1px solid var(--c-border);border-radius:8px;padding:7px 8px;background:var(--c-surface);position:relative;overflow:hidden}
.bt-tcard::before{content:'';position:absolute;left:0;top:0;bottom:0;width:3px}
.bt-tcard.out::before{background:var(--c-accent)}
.bt-tcard.in::before{background:var(--c-cyan,#12a5a5)}
.bt-tc-label{font-size:11px;color:var(--c-sub);display:flex;align-items:center;gap:5px}
.bt-tc-dot{width:6px;height:6px;border-radius:50%;background:var(--c-accent);display:inline-block}
.bt-tcard.in .bt-tc-dot{background:#12a5a5}
.bt-tc-dir{font-size:11px;color:var(--c-quat)}
.bt-tc-val{font-size:19px;font-weight:600;line-height:26px;color:var(--c-accent);white-space:nowrap;letter-spacing:-.3px}
.bt-tcard.in .bt-tc-val{color:#0e8c8c}
.bt-tc-sub{font-size:10px;color:var(--c-tert)}
.bt-chart{border:1px solid var(--c-border);border-radius:8px;padding:4px 4px 0;background:linear-gradient(180deg,#fff,#fcfdff)}
.bt-legend{display:flex;align-items:center;gap:12px;font-size:11px;color:var(--c-sub)}
.bt-lg{display:flex;align-items:center;gap:5px}
.bt-lg-line{width:14px;height:0;border-top:2px solid var(--c-accent);display:inline-block}
.bt-lg-line.in{border-top:2px dashed #12a5a5}
.bt-lg-range{margin-left:auto;color:var(--c-quat)}
.bt-no-data{border:1px dashed var(--c-border);border-radius:8px;padding:14px 10px;display:flex;flex-direction:column;gap:8px;min-height:96px;justify-content:center;background:var(--c-muted)}
.bt-nd-title{font-size:13px;font-weight:500;color:var(--c-sub)}
.bt-nd-reason{font-size:12px;color:var(--c-tert);line-height:1.5}
.bt-nd-hint{font-size:11px;color:var(--c-quat);line-height:1.5}
/* 三栏之间的流向连线：带入向/出向流量数值 */
.bt-flow{display:flex;flex-direction:column;align-items:center;gap:6px;padding:8px 4px;min-width:0}
.bt-flow-label{font-size:10px;color:var(--c-tert);white-space:nowrap}
.bt-flow-pill{width:100%;border:1px solid var(--c-border);border-radius:8px;padding:6px 4px;text-align:center;background:var(--c-surface);display:flex;flex-direction:column;gap:2px;box-shadow:0 1px 3px rgba(31,35,41,.04)}
.bt-flow-pill.in{border-color:rgba(47,111,237,.35);background:#f5f8ff}
.bt-flow-pill.out{border-color:rgba(18,165,165,.35);background:#f2fbfa}
.bt-flow-k{font-size:10px;color:var(--c-tert)}
.bt-flow-v{font-size:12px;font-weight:600;color:var(--c-accent);white-space:nowrap}
.bt-flow-pill.out .bt-flow-v{color:#0e8c8c}
.bt-flow-svg{width:100%;flex:1;min-height:70px}
.bt-flow-sub{font-size:10px;color:var(--c-quat);white-space:nowrap}
@keyframes dashmove{to{stroke-dashoffset:-24}}
.bt-dash{stroke-dasharray:5 7;animation:dashmove .9s linear infinite}
.bt-foot{font-size:12px;color:var(--c-tert);margin-top:auto;line-height:18px}
.bt-hint{font-size:11px;color:var(--c-tert);background:var(--c-muted);border-radius:6px;padding:5px 8px;line-height:16px}
.bt-ls{display:flex;align-items:center;gap:8px;border:1px solid var(--c-border);border-radius:8px;padding:8px;cursor:pointer;transition:border-color .15s}
.bt-ls:hover,.bt-ls.on{border-color:var(--c-text)}
.bt-dot{width:8px;height:8px;border-radius:50%;flex:none;background:var(--c-positive)}
.bt-dot.r{background:var(--c-danger)}
.bt-ls-main{flex:1;min-width:0}
.bt-lname{font-size:13px;font-weight:500;line-height:18px}
.bt-lsub{font-size:12px;color:var(--c-tert)}
/* 每个监听器独立的入网 / 出网双值 */
.bt-lio{display:flex;gap:6px;margin-top:5px;flex-wrap:wrap}
.bt-lio-item{display:inline-flex;align-items:center;gap:4px;border:1px solid var(--c-border);border-radius:5px;padding:1px 6px;font-size:11px;line-height:16px;white-space:nowrap}
.bt-lio-item.in{border-color:rgba(18,165,165,.3);background:#f2fbfa;color:#0e8c8c}
.bt-lio-item.out{border-color:rgba(47,111,237,.3);background:#f2f6ff;color:var(--c-accent)}
.bt-lio-arr{font-style:normal;font-size:12px;font-weight:600;line-height:14px}
.bt-lio-k{color:var(--c-tert)}
.bt-lio-v{font-size:11px;font-weight:600}
.bt-lio.none .bt-lio-item{opacity:.55;filter:grayscale(1)}
/* 各监听器合计与公网出入网对账 */
.bt-lio-sum{display:flex;align-items:center;gap:8px;flex-wrap:wrap;border:1px dashed var(--c-border);border-radius:8px;padding:6px 8px;background:var(--c-muted);font-size:11px;margin-top:2px}
.bt-lio-sum-t{color:var(--c-tert)}
.bt-lio-sum-v{font-weight:600}
.bt-lio-sum-v.in{color:#0e8c8c}
.bt-lio-sum-v.out{color:var(--c-accent)}
.bt-lio-sum-eq{margin-left:auto;color:var(--c-quat);white-space:nowrap}
.bt-ltraffic{display:inline-flex;align-items:center;gap:4px;margin-top:4px;font-size:11px;color:var(--c-accent);background:#f2f6ff;border-radius:5px;padding:1px 6px;line-height:16px}
.bt-ltraffic.none{color:var(--c-quat);background:var(--c-muted)}
.bt-lt-ico{font-size:11px;opacity:.75}
.bt-link{font-size:11px;color:var(--c-sub);margin:-4px 0 0 16px;line-height:17px}
.bt-link.hot{color:var(--c-danger)}
.bt-link b{font-weight:600;color:var(--c-text)}
.bt-member{display:inline-block;margin-left:4px;color:#0e8c8c;background:#f2fbfa;border-radius:5px;padding:0 5px;font-size:10px}
.bt-bind{display:flex;align-items:center;gap:6px;border:1px solid rgba(47,111,237,.28);background:#f2f6ff;border-radius:8px;padding:6px 9px;font-size:11px}
.bt-bind-k{color:var(--c-tert)}
.bt-bind-v{color:var(--c-accent);font-weight:600;flex:1;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.bt-bind-n{color:var(--c-accent);background:rgba(47,111,237,.1);border-radius:5px;padding:1px 6px;white-space:nowrap}
.bt-pin{font-size:11px;padding:1px 6px;border-radius:6px;background:rgba(229,72,77,.12);color:var(--c-danger);white-space:nowrap}
.bt-hd,.bt-hr{display:grid;grid-template-columns:minmax(96px,1.2fr) 1fr 1fr 64px;gap:8px;align-items:center}
.bt-hd{font-size:12px;color:var(--c-tert);padding:0 8px}
.bt-hr{border-radius:8px;padding:7px 8px;border:1px solid transparent}
.bt-hr.abn{background:rgba(229,72,77,.09);border-color:rgba(229,72,77,.35)}
.bt-hr.dim{opacity:.35}
.bt-hr.hl{border-color:var(--c-text)}
.bt-hn{font-size:13px;font-weight:500;line-height:18px}
.bt-role{font-size:11px;color:var(--c-tert)}
.bt-bar{height:5px;border-radius:99px;background:var(--c-muted);overflow:hidden}
.bt-bar i{display:block;height:100%;border-radius:99px;background:var(--c-accent)}
.bt-bar i.w{background:var(--c-warning)}
.bt-bar i.r{background:var(--c-danger)}
.bt-pc{font-size:12px;color:var(--c-sub);display:flex;align-items:center;gap:6px}
.bt-pc .bt-bar{flex:1}
.bt-st{font-size:12px;text-align:right}
.bt-st.crit{color:var(--c-danger)}
.bt-st.warn{color:var(--c-warning)}
.bt-st.ok{color:var(--c-positive)}
.bt-empty{padding:20px;text-align:center;color:var(--c-tert);font-size:13px}
.bt-note{margin-top:12px;font-size:12px;color:var(--c-tert);line-height:20px;border-top:1px solid var(--c-border);padding-top:10px;display:flex;gap:16px;flex-wrap:wrap}
.bt-note b{color:var(--c-sub);font-weight:400}
@media(max-width:1180px){.bt-grid{grid-template-columns:minmax(210px,1fr) 78px minmax(270px,1.2fr) 78px minmax(220px,1fr)}.bt-eip-bw{display:none}.bt-tc-val{font-size:16px}}
@media(max-width:1000px){.bt-grid{grid-template-columns:190px 70px 288px 70px minmax(230px,1fr)}.bt-kpis{grid-template-columns:repeat(2,1fr)}}
</style>
