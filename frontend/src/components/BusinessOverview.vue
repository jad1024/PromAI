<template>
  <section class="ov">
    <!-- 指挥条：需关注为主指标，其余为辅 -->
    <div class="ov-kpis">
      <div class="ov-kpi ov-kpi--hero">
        <div class="ov-kpi-top"><span class="ov-kpi-label">需关注节点</span><span class="ov-ico n2">!</span></div>
        <div class="ov-kpi-val" :class="abnormal ? 'v-bad' : 'v-ok'">{{ abnormal }}<small> / {{ nodes.length }}</small></div>
        <div class="ov-kpi-sub"><b class="t-crit">{{ critCount }} 异常</b> · <b class="t-warn">{{ warnCount }} 高负载</b></div>
        <div class="ov-kpi-spark">
          <i v-for="(h, i) in miniBars" :key="i" :class="h" :style="{ height: barHeight(h) }"></i>
        </div>
      </div>
      <div class="ov-kpi">
        <div class="ov-kpi-top"><span class="ov-kpi-label">API 探测成功率</span><span class="ov-ico n3">↗</span></div>
        <div class="ov-kpi-val" :class="apiRate < 95 ? 'v-bad' : 'v-ok'">{{ apiRate }}<small>%</small></div>
        <div class="ov-kpi-sub">{{ apiOk }} / {{ apiTotal }} 接口通过</div>
        <div class="ov-track"><i :style="{ width: apiRate + '%' }" :class="apiRate < 95 ? 'low' : ''"></i></div>
      </div>
      <div class="ov-kpi">
        <div class="ov-kpi-top"><span class="ov-kpi-label">{{ levelLabel }}总数</span><span class="ov-ico n1">◉</span></div>
        <div class="ov-kpi-val">{{ nodes.length }}</div>
        <div class="ov-kpi-sub">{{ levelLabel }}节点 · 点击卡片下钻</div>
      </div>
      <div class="ov-kpi">
        <div class="ov-kpi-top"><span class="ov-kpi-label">资源规模</span><span class="ov-ico n4">≣</span></div>
        <div class="ov-kpi-val">{{ hostTotal }} <small>台</small></div>
        <div class="ov-kpi-sub">{{ elbTotal }} 个 ELB · 来自华为云 API</div>
      </div>
    </div>

    <div class="ov-tools">
      <div class="ov-live"><span class="ov-live-dot"></span>{{ liveLabel }} <b>{{ clock }}</b></div>
      <div class="ov-search">
        <span class="ov-search-ico">⌕</span>
        <input :value="query" @input="emit('update:query', ($event.target as HTMLInputElement).value)" placeholder="搜索项目 / ELB / API…" />
        <button v-if="query" class="ov-clear" @click="emit('update:query', '')">×</button>
      </div>
      <div class="ov-seg">
        <button v-for="f in filters" :key="f.v" :class="{ on: filter === f.v }" @click="emit('update:filter', f.v)">{{ f.t }}</button>
      </div>
      <div class="ov-seg ov-view">
        <button :class="{ on: mode === 'firemap' }" @click="emit('update:mode', 'firemap')">◉ 灭火图</button>
        <button :class="{ on: mode === 'list' }" @click="emit('update:mode', 'list')">☰ 列表</button>
      </div>
    </div>

    <div v-if="mode === 'list'" class="ov-list">
      <table>
        <thead>
          <tr><th>名称</th><th>层级</th><th>状态</th><th>ELB</th><th>主机</th><th>API 探测</th><th>规模</th><th></th></tr>
        </thead>
        <tbody>
          <tr v-for="n in shown" :key="n.key" :class="'lv-' + n.status" @click="emit('drill', n)">
            <td class="ov-name"><i class="ov-dot" :class="n.status"></i>{{ n.name }}</td>
            <td>{{ levelName(n.level) }}</td>
            <td><span class="ov-st" :class="n.status">{{ statusName(n.status) }}</span></td>
            <td>{{ n.elbs ?? '—' }}</td>
            <td>{{ n.hosts ?? '—' }}</td>
            <td>
              <template v-if="n.api?.length">
                <span :class="apiBad(n) ? 'ov-apibad' : 'ov-apiok'">{{ apiOkOf(n) }}/{{ n.api.length }}</span>
              </template>
              <span v-else class="ov-dim">—</span>
            </td>
            <td>
              <span class="ov-size"><i :style="{ width: Math.min(100, n.size * 20) + '%' }"></i></span>
            </td>
            <td class="ov-go">下钻 ›</td>
          </tr>
        </tbody>
      </table>
      <div v-if="!shown.length" class="ov-empty">没有匹配节点，试试清除搜索或切换筛选</div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, watch, ref, onUnmounted } from 'vue'
import type { FiremapNode, FiremapStatus } from '../types/firemap'

type Mode = 'firemap' | 'list'
type Filter = 'all' | FiremapStatus

const props = withDefaults(defineProps<{
  nodes: FiremapNode[]
  levelLabel?: string
  levelNames?: Record<string, string>
  mode?: Mode
  query?: string
  filter?: Filter
  liveLabel?: string
  // 顶层已去掉项目层，ELB 节点不携带 hosts/elbs 汇总字段；
  // 由父级传入 CES/ECS 真实总数，避免 KPI 错误显示 0。
  hostTotalOverride?: number
  elbTotalOverride?: number
}>(), {
  levelLabel: '节点',
  levelNames: () => ({ project: '项目', elb: 'ELB', pool: '后端组', host: '主机' }),
  mode: 'firemap',
  query: '',
  filter: 'all',
  liveLabel: '实时轮询',
})

const emit = defineEmits<{
  (e: 'update:mode', v: Mode): void
  (e: 'update:query', v: string): void
  (e: 'update:filter', v: Filter): void
  (e: 'change', nodes: FiremapNode[]): void
  (e: 'drill', n: FiremapNode): void
}>()

const filters: Array<{ v: Filter; t: string }> = [
  { v: 'all', t: '全部' }, { v: 'crit', t: '异常' }, { v: 'warn', t: '高负载' }, { v: 'ok', t: '正常' },
]

const critCount = computed(() => props.nodes.filter(n => n.status === 'crit').length)
const warnCount = computed(() => props.nodes.filter(n => n.status === 'warn').length)
const abnormal = computed(() => critCount.value + warnCount.value)
const apiAll = computed(() => props.nodes.flatMap(n => n.api || []))
const apiTotal = computed(() => apiAll.value.length)
const apiOk = computed(() => apiAll.value.filter(p => p.status === 'ok').length)
const apiRate = computed(() => apiTotal.value ? Math.round(apiOk.value / apiTotal.value * 1000) / 10 : 100)
const hostTotal = computed(() => props.hostTotalOverride ?? props.nodes.reduce((s, n) => s + (n.hosts || 0), 0))
const elbTotal = computed(() => props.elbTotalOverride ?? props.nodes.reduce((s, n) => s + (n.elbs || 0), 0))

// 迷你分布条：按当前层节点状态序列，给 KPI 一点态势节奏（非额外数据）。
const miniBars = computed(() => props.nodes.slice(0, 12).map(n => n.status))
function barHeight(s: FiremapStatus) { return (s === 'crit' ? 90 : s === 'warn' ? 62 : 34) + '%' }

// 最近同步时钟：仅作状态信号，不触发真实请求（真实轮次由父级/后端负责）。
const clock = ref('')
function tick() { clock.value = new Date().toLocaleTimeString('zh-CN', { hour12: false }) }
tick()
const timer = window.setInterval(tick, 1000)
onUnmounted(() => window.clearInterval(timer))

function apiOkOf(n: FiremapNode) { return (n.api || []).filter(p => p.status === 'ok').length }
function apiBad(n: FiremapNode) { return (n.api || []).some(p => p.status !== 'ok') }
function levelName(l: string) { return props.levelNames[l] || l }
function statusName(s: FiremapStatus) { return s === 'crit' ? '异常' : s === 'warn' ? '高负载' : '正常' }

const shown = computed(() => {
  const q = props.query.trim().toLowerCase()
  return props.nodes.filter(n => {
    if (props.filter !== 'all' && n.status !== props.filter) return false
    if (!q) return true
    if (n.name.toLowerCase().includes(q)) return true
    return (n.api || []).some(p =>
      p.name.toLowerCase().includes(q) || p.path.toLowerCase().includes(q) || (p.target || '').toLowerCase().includes(q))
  }).slice().sort((a, b) => {
    const rank: Record<FiremapStatus, number> = { crit: 0, warn: 1, ok: 2 }
    return rank[a.status] - rank[b.status] || b.size - a.size
  })
})

watch(shown, v => emit('change', v), { immediate: true })
defineExpose({ shown })
</script>

<style scoped>
.ov{--c-ok:#3fb37f;--c-bad:#e5484d;--c-warn:#e0a026;--c-brand:#6d4bc4;--c-tert:#9aa1ac;--c-line:#e8e6ef;--c-ink:#1f2329}
.ov-kpis{display:grid;grid-template-columns:1.25fr 1fr 1fr 1fr;gap:10px;margin-bottom:12px}
.ov-kpi{position:relative;background:#fff;border:1px solid var(--c-line);border-radius:11px;padding:13px 16px 12px;min-height:104px;overflow:hidden;box-shadow:0 1px 2px rgba(31,35,41,.03);transition:box-shadow .2s,transform .2s}
.ov-kpi:hover{box-shadow:0 6px 18px rgba(109,75,196,.09);transform:translateY(-1px)}
.ov-kpi:before{content:'';position:absolute;left:0;top:0;bottom:0;width:3px;background:#d9d4e8}
.ov-kpi--hero:before{background:linear-gradient(180deg,var(--c-bad),#f0836f)}
.ov-kpi--hero{background:linear-gradient(135deg,#fff 60%,#fff7f5 100%);border-color:#f2dcd8}
.ov-kpi:nth-child(2):before{background:var(--c-ok)}
.ov-kpi:nth-child(3):before{background:var(--c-brand)}
.ov-kpi:nth-child(4):before{background:#8a7fc0}
.ov-kpi-top{display:flex;align-items:center;justify-content:space-between}
.ov-kpi-label{font-size:12px;color:#767084;letter-spacing:.2px}
.ov-ico{width:22px;height:22px;border-radius:6px;display:flex;align-items:center;justify-content:center;font-size:12px;color:#8a7fc0;background:#f3f0fa}
.ov-ico.n2{color:var(--c-bad);background:#fdece9}
.ov-ico.n3{color:var(--c-ok);background:#eaf7f0}
.ov-ico.n4{color:#6d5fb0;background:#f0edfa}
.ov-kpi-val{font-size:28px;line-height:36px;font-weight:700;color:var(--c-ink);font-variant-numeric:tabular-nums;margin-top:3px;letter-spacing:-.5px}
.ov-kpi-val small{font-size:13px;font-weight:500;color:var(--c-tert);letter-spacing:0}
.ov-kpi-val.v-bad{color:var(--c-bad)}
.ov-kpi-val.v-ok{color:var(--c-ok)}
.ov-kpi-sub{font-size:11px;color:var(--c-tert);margin-top:1px}
.ov-kpi-sub b{font-weight:600}
.ov-kpi-sub .t-crit{color:var(--c-bad)}
.ov-kpi-sub .t-warn{color:var(--c-warn)}
.ov-kpi-spark{position:absolute;right:14px;bottom:12px;display:flex;align-items:flex-end;gap:3px;height:26px;opacity:.85}
.ov-kpi-spark i{width:5px;border-radius:2px 2px 0 0;background:#e3dfea}
.ov-kpi-spark i.crit{background:var(--c-bad)}
.ov-kpi-spark i.warn{background:var(--c-warn)}
.ov-kpi-spark i.ok{background:#cfc9dd}
.ov-track{height:4px;border-radius:3px;background:#eef0f3;overflow:hidden;margin-top:9px;max-width:150px}
.ov-track i{display:block;height:100%;background:var(--c-ok);border-radius:3px;transition:width .4s}
.ov-track i.low{background:var(--c-warn)}
.ov-tools{display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-bottom:12px}
.ov-live{display:flex;align-items:center;gap:6px;font-size:11px;color:#6f7684;background:#faf9fd;border:1px solid var(--c-line);border-radius:7px;padding:6px 10px;white-space:nowrap}
.ov-live b{font-variant-numeric:tabular-nums;color:#4a5261;font-weight:600}
.ov-live-dot{width:7px;height:7px;border-radius:50%;background:var(--c-ok);box-shadow:0 0 0 0 rgba(63,179,127,.5);animation:ovpulse 2s infinite}
@keyframes ovpulse{70%{box-shadow:0 0 0 6px rgba(63,179,127,0)}100%{box-shadow:0 0 0 0 rgba(63,179,127,0)}}
.ov-search{position:relative;flex:1;min-width:200px;max-width:320px}
.ov-search-ico{position:absolute;left:11px;top:50%;transform:translateY(-50%);color:#a7a0b4;font-size:16px}
.ov-search input{width:100%;box-sizing:border-box;border:1px solid var(--c-line);border-radius:7px;padding:7px 28px 7px 31px;font-size:12px;outline:none;background:#fff;color:var(--c-ink);transition:border-color .15s,box-shadow .15s}
.ov-search input:focus{border-color:#b3a0e0;box-shadow:0 0 0 3px rgba(109,75,196,.1)}
.ov-clear{position:absolute;right:6px;top:50%;transform:translateY(-50%);border:0;background:none;color:#a7a0b4;cursor:pointer;font-size:16px}
.ov-seg{display:inline-flex;border:1px solid var(--c-line);border-radius:7px;overflow:hidden;background:#fff}
.ov-seg button{border:0;background:#fff;color:#767084;font-size:12px;padding:7px 12px;cursor:pointer;border-right:1px solid var(--c-line);transition:all .15s}
.ov-seg button:last-child{border-right:0}
.ov-seg button:hover{background:#f7f4fd;color:var(--c-brand)}
.ov-seg button.on{background:#f0ebfa;color:var(--c-brand);font-weight:600}
.ov-view{margin-left:auto}
.ov-list{background:#fff;border:1px solid var(--c-line);border-radius:11px;overflow:hidden;box-shadow:0 1px 2px rgba(31,35,41,.03)}
.ov-list table{width:100%;border-collapse:collapse;font-size:12px}
.ov-list th{background:#faf9fc;color:#8a8397;font-weight:500;text-align:left;padding:9px 14px;border-bottom:1px solid var(--c-line)}
.ov-list td{padding:10px 14px;border-bottom:1px solid #f3f2f6;color:#5c6470}
.ov-list tbody tr{cursor:pointer;transition:background .12s}
.ov-list tbody tr:hover{background:#f8f6fd}
.ov-list tr.lv-crit{background:#fff9f8}
.ov-list tr.lv-warn{background:#fffdf8}
.ov-name{font-weight:600;color:var(--c-ink);display:flex;align-items:center;gap:7px}
.ov-dot{width:7px;height:7px;border-radius:50%;flex:none}
.ov-dot.crit{background:var(--c-bad)}
.ov-dot.warn{background:var(--c-warn)}
.ov-dot.ok{background:var(--c-ok)}
.ov-st{display:inline-block;font-size:11px;padding:2px 9px;border-radius:10px;font-weight:500}
.ov-st.ok{background:#eaf7f0;color:var(--c-ok)}
.ov-st.warn{background:#fdf4e4;color:#c8871a}
.ov-st.crit{background:#fdece9;color:var(--c-bad)}
.ov-apibad{color:var(--c-bad);font-weight:600;font-variant-numeric:tabular-nums}
.ov-apiok{color:var(--c-ok);font-variant-numeric:tabular-nums}
.ov-dim{color:#b6bcc8}
.ov-size{display:inline-block;width:70px;height:6px;border-radius:3px;background:#eeecf3;overflow:hidden;vertical-align:middle}
.ov-size i{display:block;height:100%;background:#a794d4;border-radius:3px}
.ov-go{color:var(--c-brand);white-space:nowrap}
.ov-empty{padding:30px;text-align:center;color:var(--c-tert);font-size:12px}
@media(max-width:1000px){.ov-kpis{grid-template-columns:repeat(2,minmax(0,1fr))}.ov-view{margin-left:0}}
</style>
