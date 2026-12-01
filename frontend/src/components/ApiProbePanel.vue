<template>
  <section class="ap">
    <div class="ap-head">
      <div class="ap-title">
        <span class="ap-pulse"></span>
        业务 API 探测
        <span class="ap-sub">主动拨测 · 周期可在顶部调整</span>
      </div>
      <div class="ap-stats">
        <span class="ap-stat"><b>{{ total }}</b> 接口</span>
        <span class="ap-stat s-ok"><b>{{ okCount }}</b> 成功</span>
        <span class="ap-stat s-bad"><b>{{ badCount }}</b> 异常</span>
        <span class="ap-stat"><b>{{ avgLatency }}</b> ms 平均</span>
      </div>
      <button class="ap-filter" :class="{ on: onlyBad }" @click="onlyBad = !onlyBad">
        <span class="ap-filter-dot"></span>{{ onlyBad ? '仅看异常' : '仅看异常' }}
      </button>
    </div>

    <div class="ap-scroll">
      <table class="ap-table">
        <thead>
          <tr>
            <th>所属后端组</th>
            <th>API 名称</th>
            <th>请求</th>
            <th>探测结果</th>
            <th>HTTP</th>
            <th>耗时</th>
            <th>成功率（5m）</th>
            <th>探测时间</th>
            <th>目标</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="r in rows" :key="r.node.key + r.probe.key"
            :class="'row-' + r.probe.status"
            @click="emit('drill', r.node)"
            tabindex="0"
            :aria-label="r.probe.name + ' ' + labelOf(r.probe.status) + '，回车查看链路'"
            @keydown.enter.prevent="emit('drill', r.node)"
            title="点击查看该项目链路"
          >
            <td class="ap-project">{{ r.node.name }}</td>
            <td class="ap-api">{{ r.probe.name }}</td>
            <td><code>{{ r.probe.method }} {{ r.probe.path }}</code></td>
            <td><span class="ap-badge" :class="r.probe.status">{{ labelOf(r.probe.status) }}</span></td>
            <td :class="'code-' + r.probe.status">{{ r.probe.code || '—' }}</td>
            <td :class="{ 'ap-slow': r.probe.latency >= 1000 }">{{ r.probe.latency }} <span class="ap-unit">ms</span></td>
            <td>
              <div class="ap-rate"><i :style="{ width: r.probe.rate + '%' }" :class="r.probe.rate < 95 ? 'low' : ''"></i></div>
              <span class="ap-rate-txt">{{ r.probe.rate.toFixed(1) }}%</span>
            </td>
            <td class="ap-time">{{ r.probe.checkedAt }}</td>
            <td class="ap-target">
              {{ r.probe.target || '—' }}
              <span v-if="r.probe.targetHost" class="ap-host" :title="r.probe.targetHost">{{ r.probe.targetHost }}</span>
              <span v-if="r.probe.targetType" class="ap-tt">{{ targetTypeName(r.probe.targetType) }}</span>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!rows.length" class="ap-empty">
        {{ all.length ? '当前筛选下没有探测记录' : '该层暂无业务 API 探测数据' }}
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import type { FiremapNode, ApiProbe, ProbeStatus } from '../types/firemap'

const props = withDefaults(defineProps<{
  nodes: FiremapNode[]
  title?: string
}>(), { title: '业务 API 探测' })

const emit = defineEmits<{ (e: 'drill', node: FiremapNode): void }>()
const onlyBad = ref(false)

const all = computed(() => {
  const rows: Array<{ node: FiremapNode; probe: ApiProbe }> = []
  for (const node of props.nodes) {
    for (const p of node.api || []) rows.push({ node, probe: p })
  }
  const rank: Record<ProbeStatus, number> = { fail: 0, timeout: 1, ok: 2 }
  return rows.sort((a, b) => rank[a.probe.status] - rank[b.probe.status] || b.probe.latency - a.probe.latency)
})
const total = computed(() => all.value.length)
const okCount = computed(() => all.value.filter(r => r.probe.status === 'ok').length)
const badCount = computed(() => total.value - okCount.value)
const avgLatency = computed(() => total.value
  ? Math.round(all.value.reduce((s, r) => s + r.probe.latency, 0) / total.value)
  : 0)
const rows = computed(() => onlyBad.value ? all.value.filter(r => r.probe.status !== 'ok') : all.value)
function labelOf(s: ProbeStatus) { return s === 'ok' ? '成功' : s === 'fail' ? '失败' : '超时' }
function targetTypeName(t?: string) {
  return ({ domain: '域名', internal: '内网', ecs_tag: 'ECS标签', as_group: 'AS组' } as Record<string, string>)[t || ''] || ''
}
</script>

<style scoped>
.ap{--c-ok:#3fb37f;--c-bad:#e5484d;--c-warn:#e0a026;--c-brand:#6d4bc4;--c-tert:#9aa1ac;--c-line:#e8e6ef;background:#fff;border:1px solid var(--c-line);border-radius:11px;margin-top:14px;overflow:hidden;box-shadow:0 1px 2px rgba(31,35,41,.03)}
.ap-head{display:flex;align-items:center;gap:14px;flex-wrap:wrap;padding:11px 16px;border-bottom:1px solid var(--c-line);background:linear-gradient(180deg,#fcfbfe,#fff)}
.ap-title{display:flex;align-items:center;gap:8px;font-size:14px;font-weight:600;color:#1f2329;white-space:nowrap}
.ap-pulse{width:8px;height:8px;border-radius:50%;background:var(--c-ok);box-shadow:0 0 0 0 rgba(63,179,127,.5);animation:appulse 2s infinite}
@keyframes appulse{70%{box-shadow:0 0 0 7px rgba(63,179,127,0)}100%{box-shadow:0 0 0 0 rgba(63,179,127,0)}}
.ap-sub{font-size:11px;font-weight:400;color:var(--c-tert)}
.ap-stats{display:flex;gap:16px;font-size:12px;color:#767084;margin-left:auto}
.ap-stat b{font-size:14px;color:#1f2329;margin-right:3px;font-variant-numeric:tabular-nums;font-weight:700}
.ap-stat.s-ok b{color:var(--c-ok)}
.ap-stat.s-bad b{color:var(--c-bad)}
.ap-filter{border:1px solid var(--c-line);background:#fff;color:#767084;border-radius:7px;padding:6px 11px;font-size:12px;cursor:pointer;white-space:nowrap;transition:all .15s;display:flex;align-items:center;gap:6px}
.ap-filter:hover{border-color:#c3b3e6;color:var(--c-brand)}
.ap-filter-dot{width:7px;height:7px;border-radius:50%;border:1.5px solid #b9b2c6}
.ap-filter.on{background:#fdf0ef;border-color:#f2b3ab;color:var(--c-bad)}
.ap-filter.on .ap-filter-dot{background:var(--c-bad);border-color:var(--c-bad)}
.ap-scroll{max-height:330px;overflow:auto}
.ap-table{width:100%;border-collapse:collapse;font-size:12px;white-space:nowrap}
.ap-table th{position:sticky;top:0;background:#faf9fc;color:#8a8397;font-weight:500;text-align:left;padding:9px 12px;border-bottom:1px solid var(--c-line);z-index:1}
.ap-table td{padding:9px 12px;border-bottom:1px solid #f3f2f6;color:#5c6470}
.ap-table tbody tr{cursor:pointer;transition:background .12s;outline:none}
.ap-table tbody tr:hover,.ap-table tbody tr:focus-visible{background:#f7f4fd}
.ap-table tbody tr td:first-child{position:relative}
.ap-table tbody tr.row-fail td:first-child:before,.ap-table tbody tr.row-timeout td:first-child:before{content:'';position:absolute;left:0;top:0;bottom:0;width:3px}
.ap-table tbody tr.row-fail td:first-child:before{background:var(--c-bad)}
.ap-table tbody tr.row-timeout td:first-child:before{background:var(--c-warn)}
.ap-table tbody tr.row-fail{background:#fff9f8}
.ap-table tbody tr.row-timeout{background:#fffdf8}
.ap-table tbody tr.row-fail:hover{background:#fff1ef}
.ap-project{font-weight:600;color:#1f2329}
.ap-api{color:var(--c-brand)}
.ap-table code{font-family:ui-monospace,SFMono-Regular,Consolas,monospace;font-size:11px;color:#6f687e;background:#f5f3fa;padding:2px 6px;border-radius:4px}
.ap-badge{display:inline-flex;align-items:center;gap:5px;font-size:11px;padding:2px 9px;border-radius:10px;font-weight:500}
.ap-badge:before{content:'';width:5px;height:5px;border-radius:50%;background:currentColor}
.ap-badge.ok{background:#eaf7f0;color:var(--c-ok)}
.ap-badge.fail{background:#fdece9;color:var(--c-bad)}
.ap-badge.timeout{background:#fdf4e4;color:#c8871a}
.code-fail{color:var(--c-bad);font-weight:700;font-variant-numeric:tabular-nums}
.code-timeout{color:var(--c-warn);font-weight:600;font-variant-numeric:tabular-nums}
.ap-slow{color:var(--c-bad);font-weight:700;font-variant-numeric:tabular-nums}
.ap-unit{font-size:10px;color:var(--c-tert);font-weight:400}
.ap-rate{display:inline-block;width:58px;height:6px;background:#eeecf3;border-radius:3px;overflow:hidden;vertical-align:middle;margin-right:6px}
.ap-rate i{display:block;height:100%;background:var(--c-ok);border-radius:3px}
.ap-rate i.low{background:var(--c-warn)}
.ap-rate-txt{font-variant-numeric:tabular-nums;color:#6f687e}
.ap-time,.ap-target{color:var(--c-tert);font-variant-numeric:tabular-nums}
.ap-host{display:block;max-width:210px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:#2f6fed;font-family:ui-monospace,Consolas,monospace;font-size:10px}
.ap-tt{display:inline-block;margin-left:6px;padding:1px 5px;border-radius:4px;background:#f2f6ff;color:#2f6fed;font-size:10px}
.ap-empty{padding:28px;text-align:center;color:var(--c-tert);font-size:12px}
@media(max-width:1100px){.ap-stats{margin-left:0;width:100%;order:3}.ap-scroll{max-height:260px}}
</style>
