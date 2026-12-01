<template>
  <div class="fm">
    <div class="fm-head">
      <div class="fm-title">
        <span class="fm-title-mark"></span>{{ title }}
        <span class="fm-badge">{{ badge }}</span>
      </div>
      <div class="fm-crumb">
        <a v-for="(c, i) in path" :key="c.key + i" @click="emit('crumb', i)">{{ c.name }}</a>
        <span v-if="path.length" class="fm-cur">› {{ currentName }}</span>
      </div>
    </div>

    <div class="fm-stage">
      <div v-if="!nodes.length" class="fm-empty">没有匹配节点，试试清除搜索或切换筛选</div>
      <div v-else class="fm-grid">
        <button
          v-for="n in ordered" :key="n.key" class="fm-card"
          :class="['st-' + n.status, { dim: dimmed(n) }]"
          @click="emit('drill', n)">
          <div class="fm-card-accent"></div>
          <div class="fm-card-top">
            <span class="fm-icon" :class="'st-' + n.status">{{ levelIcon(n.level) }}</span>
            <span class="fm-level">{{ levelName(n.level) }}</span>
            <span class="fm-status" :class="n.status">{{ statusName(n.status) }}</span>
            <!-- 异常计数醒目徽章：放在卡片顶部，替代底部小字，让异常一眼可见 -->
            <span v-if="(n.allFaults?.length || 0) > 0" class="fm-abn-badge" :class="n.status">
              ⚠ {{ n.allFaults!.length }} 项异常
            </span>
          </div>
          <div class="fm-name" :title="n.name">{{ n.name }}</div>
          <div class="fm-sub">{{ n.sub || '—' }}</div>
          <!-- ELB 卡片实时带宽 + 使用率 + 所选基准环比 -->
          <div v-if="n.level === 'elb' && hasFlow(n)" class="fm-flow">
            <div class="fm-flow-row">
              <span class="fm-flow-k in">↓ 入网</span>
              <b class="fm-flow-v">{{ fmtMbps(n, 'in') }}</b>
              <span class="fm-flow-usage" :class="usageClass(usageOf(n, 'in'))">使用 {{ fmtUsage(usageOf(n, 'in')) }}</span>
              <span class="fm-flow-chg" :class="changeClass(n.inChange)">{{ changeText(n.inChange) }}</span>
            </div>
            <div class="fm-flow-row">
              <span class="fm-flow-k out">↑ 出网</span>
              <b class="fm-flow-v">{{ fmtMbps(n, 'out') }}</b>
              <span class="fm-flow-usage" :class="usageClass(usageOf(n, 'out'))">使用 {{ fmtUsage(usageOf(n, 'out')) }}</span>
              <span class="fm-flow-chg" :class="changeClass(n.outChange)">{{ changeText(n.outChange) }}</span>
            </div>
            <div class="fm-flow-split2">{{ n.publicAvailable === false ? '内外网拆分不可用' : '入网 · 内 ' + mbpsText(bpsToMbps(n.privateInBps)) + ' / 公 ' + mbpsText(bpsToMbps(n.publicInBps)) + '（公使用率 ' + fmtUsage(usageFrom(n.publicInUsage, bpsToMbps(n.publicInBps))) + '）' }}</div>
            <div v-if="(n.bandwidthMbps || 0) <= 0" class="fm-flow-note">带宽规格未上报，使用率按估算基准计算</div>
            <div v-else-if="n.publicAvailable === false" class="fm-flow-note">公网指标暂无数据（无 EIP / 缺 SYS.VPC 权限）</div>
          </div>
          <div class="fm-metrics">
            <span v-if="n.elbs !== undefined" class="fm-metric"><b>{{ n.elbs }}</b> ELB</span>
            <span v-if="n.hosts !== undefined" class="fm-metric"><b>{{ n.hosts }}</b> 主机</span>
            <span v-if="n.api?.length" class="fm-metric" :class="apiBad(n) ? 'bad' : 'good'">
              <b>{{ apiOkOf(n) }}/{{ n.api.length }}</b> API{{ apiBad(n) ? ' 失败' : '' }}
            </span>
            <span v-if="n.children?.length" class="fm-metric"><b>{{ n.children.length }}</b> 下层</span>
          </div>
          <!-- 逐层故障项：只展示最严重 1 条，避免多条指标把卡片堆满；其余折叠为计数 -->
          <div v-if="topFaults(n).length" class="fm-faults">
            <div v-for="(f, i) in topFaults(n)" :key="i" class="fm-fault" :class="f.status" :title="f.name + ' · ' + f.metric + ' · ' + levelName(f.level)">
              <i class="fm-fault-dot"></i>
              <span class="fm-fault-lv">{{ levelName(f.level) }}</span>
              <span class="fm-fault-name">{{ f.name }}</span>
              <span class="fm-fault-metric">{{ f.metric }}</span>
            </div>
            <div v-if="(n.allFaults?.length || 0) > topFaults(n).length" class="fm-fault-more">
              +{{ (n.allFaults?.length || 0) - topFaults(n).length }} 项，下钻查看
            </div>
          </div>
          <div class="fm-card-foot">
            <span class="fm-drill">{{ n.level === 'listener' ? '查看链路' : '下钻 ›' }}</span>
          </div>
        </button>
      </div>
    </div>

    <div class="fm-legend">
      <span><i class="lg ok"></i>正常</span>
      <span><i class="lg warn"></i>高负载</span>
      <span><i class="lg crit"></i>异常</span>
      <span class="fm-api-key"><i class="lg apiok"></i>API 全部成功</span>
      <span class="fm-api-key"><i class="lg apibad"></i>API 存在失败</span>
      <span class="fm-hint">卡片按异常优先排序 · 点击进入下一层</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { FiremapNode, FiremapLevel } from '../types/firemap'
import { statusByChange, statusByUsage, effectiveUsagePct, DEFAULT_THRESHOLDS, type AlertThresholds } from '../utils/thresholds'

const props = withDefaults(defineProps<{
  nodes: FiremapNode[]
  title?: string
  badge?: string
  currentName?: string
  path?: FiremapNode[]
  query?: string
  thresholds?: AlertThresholds
}>(), {
  title: '业务透视',
  badge: '',
  currentName: '',
  path: () => [],
  query: '',
})

const emit = defineEmits<{
  (e: 'drill', node: FiremapNode): void
  (e: 'crumb', index: number): void
}>()

const rank = { crit: 0, warn: 1, ok: 2 }
const ordered = computed(() => props.nodes.slice().sort((a, b) => rank[a.status] - rank[b.status] || b.size - a.size))

function levelIcon(l: FiremapLevel) {
  return l === 'project' ? '▣' : l === 'elb' ? '◈' : l === 'listener' ? '◎' : '◆'
}
function levelName(l: FiremapLevel) {
  return ({ project: '项目', elb: 'ELB', listener: '监听器', pool: '后端组', host: '主机', bu: 'BU' } as Record<string, string>)[l] || l
}
function statusName(s: string) { return s === 'crit' ? '异常' : s === 'warn' ? '高负载' : '正常' }
function apiOkOf(n: FiremapNode) { return (n.api || []).filter(p => p.status === 'ok').length }
function apiBad(n: FiremapNode) { return (n.api || []).some(p => p.status !== 'ok') }
function signalOf(n: FiremapNode) { return n.allFaults?.length || (n.api || []).filter(p => p.status !== 'ok').length }
function hasFlow(n: FiremapNode) { return n.inBps !== undefined || n.outBps !== undefined || n.publicInBps !== undefined }
function fmtBps(v?: number): string {
  if (v === undefined || !Number.isFinite(v)) return '—'
  if (v >= 1024 * 1024) return (v / (1024 * 1024)).toFixed(1) + ' MB/s'
  if (v >= 1024) return (v / 1024).toFixed(1) + ' KB/s'
  return v.toFixed(0) + ' B/s'
}
// 带宽展示：优先用后端算好的 Mbit/s，回退从 Byte/s 换算。
function bpsToMbps(v?: number): number | undefined {
  return v === undefined || !Number.isFinite(v) ? undefined : v * 8 / 1e6
}
function mbpsText(v?: number): string {
  return v === undefined || !Number.isFinite(v) ? '—' : v.toFixed(1) + ' Mbit/s'
}
function fmtMbps(node: FiremapNode, which: 'in' | 'out'): string {
  const mbps = which === 'in' ? node.inMbps : node.outMbps
  const bps = which === 'in' ? node.inBps : node.outBps
  const v = mbps !== undefined ? mbps : bpsToMbps(bps)
  return mbpsText(v)
}
// 最终使用率：优先后端真实规格，否则按可配置基准估算。
function usageFrom(reported: number | undefined, mbps: number | undefined): number {
  const t = props.thresholds || DEFAULT_THRESHOLDS
  return effectiveUsagePct(reported, mbps, t.defaultBandwidthMbps)
}
function usageOf(n: FiremapNode, which: 'in' | 'out'): number {
  const reported = which === 'in' ? n.inUsagePct : n.outUsagePct
  const mbps = which === 'in' ? n.inMbps : n.outMbps
  return usageFrom(reported, mbps)
}
function fmtUsage(v: number): string {
  if (!Number.isFinite(v) || v < 0) return '—'
  return v.toFixed(0) + '%'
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
// 卡片只展示最严重 1 条故障，其余折叠为「+N 项，下钻查看」，避免异常信息杂乱。
function topFaults(n: FiremapNode) {
  const rank = { crit: 0, warn: 1, ok: 2 } as const
  return (n.allFaults || []).slice().sort((a, b) => rank[a.status] - rank[b.status]).slice(0, 1)
}
function dimmed(n: FiremapNode) {
  const q = props.query.trim().toLowerCase()
  if (!q) return false
  if (n.name.toLowerCase().includes(q)) return false
  return !(n.api || []).some(p => p.name.toLowerCase().includes(q) || p.path.toLowerCase().includes(q) || (p.target || '').toLowerCase().includes(q))
}
</script>

<style scoped>
.fm { --c-text:#1f2329; --c-tert:#8a919e; --c-border:#e3e6eb; --c-accent:#2f6fed; --c-ok:#30a46c; --c-warn:#f5a524; --c-bad:#e5484d; }
.fm-head{display:flex;justify-content:space-between;align-items:flex-end;gap:16px;margin-bottom:12px}
.fm-title{font-size:16px;font-weight:600;line-height:24px;display:flex;align-items:center;color:#1f2329;letter-spacing:.2px}
.fm-title-mark{width:4px;height:16px;border-radius:2px;background:linear-gradient(180deg,var(--c-accent),#7ba7f5);margin-right:9px}
.fm-badge{font-size:11px;color:#6b7a90;background:#f2f6ff;border:1px solid #dce7ff;padding:1px 7px;border-radius:6px;font-weight:400;margin-left:8px}
.fm-crumb{font-size:12px;color:var(--c-tert);display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.fm-crumb a{color:var(--c-accent);cursor:pointer}
.fm-crumb a:hover{text-decoration:underline}
.fm-cur{color:var(--c-text);font-weight:500}
.fm-stage{position:relative;border:1px solid var(--c-border);border-radius:12px;min-height:300px;padding:14px;background:linear-gradient(180deg,#fbfcfe,#f7f9fc)}
.fm-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(210px,1fr));gap:12px}
.fm-card{position:relative;text-align:left;border:1px solid var(--c-border);border-radius:11px;background:#fff;padding:13px 14px 10px;cursor:pointer;overflow:hidden;box-shadow:0 1px 3px rgba(31,35,41,.04);transition:transform .15s,box-shadow .15s,border-color .15s;font:inherit;color:inherit;display:flex;flex-direction:column;gap:5px;min-width:0}
.fm-card:hover{transform:translateY(-2px);box-shadow:0 8px 22px rgba(31,35,41,.10);border-color:#b9cdf5}
.fm-card:focus-visible{outline:2px solid var(--c-accent);outline-offset:2px}
.fm-card.dim{opacity:.28}
.fm-card-accent{position:absolute;left:0;top:0;bottom:0;width:3px;background:var(--c-ok)}
.fm-card.st-crit .fm-card-accent{background:var(--c-bad)}
.fm-card.st-warn .fm-card-accent{background:var(--c-warn)}
.fm-card.st-crit{border-color:#f0b4b0;box-shadow:0 2px 12px rgba(229,72,77,.13)}
.fm-card.st-warn{border-color:#f0d9a8;box-shadow:0 2px 10px rgba(245,165,36,.10)}
.fm-card-top{display:flex;align-items:center;gap:7px}
.fm-icon{width:26px;height:26px;flex:none;border-radius:7px;display:flex;align-items:center;justify-content:center;font-size:14px;background:rgba(48,164,108,.12);color:var(--c-ok)}
.fm-icon.st-crit{background:rgba(229,72,77,.12);color:var(--c-bad)}
.fm-icon.st-warn{background:rgba(245,165,36,.14);color:var(--c-warn)}
.fm-level{font-size:11px;color:var(--c-tert);flex:1}
.fm-status{font-size:10px;padding:1px 6px;border-radius:6px;background:rgba(48,164,108,.12);color:var(--c-ok);white-space:nowrap}
.fm-status.warn{background:rgba(245,165,36,.14);color:var(--c-warn)}
.fm-status.crit{background:rgba(229,72,77,.12);color:var(--c-bad)}
.fm-abn-badge{font-size:10px;font-weight:600;padding:2px 7px;border-radius:6px;white-space:nowrap;background:rgba(245,165,36,.16);color:#b5760c;flex:none}
.fm-abn-badge.crit{background:var(--c-bad);color:#fff;box-shadow:0 1px 4px rgba(229,72,77,.35)}
.fm-name{font-size:14px;font-weight:600;line-height:20px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fm-sub{font-size:11px;color:var(--c-tert);line-height:16px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fm-flow{display:flex;flex-direction:column;gap:3px;background:#f6f9fd;border:1px solid #e4ecf8;border-radius:6px;padding:5px 7px;margin-top:2px}
.fm-flow-row{display:flex;align-items:center;flex-wrap:wrap;gap:3px 5px;font-size:10px;line-height:15px;min-width:0}
.fm-flow-k{font-weight:600;white-space:nowrap;flex-shrink:0}
.fm-flow-k.in{color:#0e8f8f}
.fm-flow-k.out{color:#2f6fed}
.fm-flow-v{font-size:11px;color:var(--c-text);font-variant-numeric:tabular-nums;white-space:nowrap;flex-shrink:0}
.fm-flow-split{color:var(--c-tert);font-size:10px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;flex:1}
.fm-flow-usage{padding:0 4px;border-radius:4px;font-size:10px;font-variant-numeric:tabular-nums;white-space:nowrap;flex-shrink:0}
.fm-flow-usage.ok{background:#e8f5ee;color:#0e8f5a}
.fm-flow-usage.warn{background:#fdf4e4;color:#c8871a}
.fm-flow-usage.crit{background:#fdece9;color:var(--c-bad)}
.fm-flow-usage.na{background:#eef1f5;color:#9aa1ae}
.fm-flow-split2{color:var(--c-tert);font-size:9px;font-variant-numeric:tabular-nums;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.fm-flow-chg{padding:0 4px;border-radius:4px;font-weight:600;font-variant-numeric:tabular-nums;white-space:nowrap;flex-shrink:0;margin-left:auto}
.fm-flow-chg.flat{background:#eef1f5;color:#7a8190}
.fm-flow-chg.warn{background:#fdf4e4;color:#c8871a}
.fm-flow-chg.crit{background:#fdece9;color:var(--c-bad)}
.fm-flow-note{font-size:9px;color:#a08a6a;line-height:13px}
.fm-metrics{display:flex;flex-wrap:wrap;gap:6px;margin-top:2px}
.fm-metric{font-size:10px;color:#5c6470;background:#f4f6f9;border-radius:5px;padding:2px 6px;white-space:nowrap}
.fm-metric b{font-size:11px;color:var(--c-text);font-variant-numeric:tabular-nums}
.fm-metric.good{background:#eaf7f0;color:#248a5e}
.fm-metric.bad{background:#fdece9;color:var(--c-bad)}
.fm-faults{display:flex;flex-direction:column;gap:3px;margin-top:5px;padding:5px 7px;background:#fdf7f6;border:1px solid #f6dedb;border-radius:6px}
.fm-fault{display:flex;align-items:center;gap:4px;font-size:10px;line-height:15px;min-width:0;flex-wrap:wrap}
.fm-fault.warn{background:#fffaf0}
.fm-fault-dot{width:6px;height:6px;border-radius:50%;flex:none;background:var(--c-bad)}
.fm-fault.warn .fm-fault-dot{background:var(--c-warn)}
.fm-fault-lv{color:var(--c-tert);flex:none;font-size:9px}
.fm-fault-name{color:var(--c-text);font-weight:500;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;max-width:150px}
.fm-fault-metric{color:var(--c-bad);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;flex:1;min-width:90px}
.fm-fault.warn .fm-fault-metric{color:#c8871a}
.fm-fault-more{font-size:10px;color:#a0685f;line-height:14px}
.fm-card-foot{display:flex;justify-content:space-between;align-items:center;margin-top:auto;padding-top:6px;border-top:1px dashed #eef0f4}
.fm-drill{font-size:11px;color:var(--c-accent);font-weight:500}
.fm-signal{font-size:10px;color:var(--c-bad);background:rgba(229,72,77,.1);border-radius:5px;padding:1px 6px}
.fm-empty{position:absolute;inset:0;display:flex;align-items:center;justify-content:center;color:var(--c-tert);font-size:13px;z-index:2}
.fm-legend{display:flex;align-items:center;gap:14px;margin-top:11px;font-size:12px;color:#7c8493;flex-wrap:wrap}
.fm-legend span{display:flex;align-items:center;gap:5px}
.lg{width:10px;height:10px;border-radius:50%;display:inline-block;border:2px solid}
.lg.ok{border-color:var(--c-ok);background:#eaf7f0}
.lg.warn{border-color:var(--c-warn);background:#fdf8ec}
.lg.crit{border-color:var(--c-bad);background:#fef1ef}
.lg.apiok{border-color:var(--c-ok);background:#eaf7f0}
.lg.apibad{border-color:var(--c-bad);background:#fdece9}
.fm-hint{margin-left:auto;color:#a7a0b4}
@media(max-width:1000px){.fm-hint{margin-left:0}}
</style>
