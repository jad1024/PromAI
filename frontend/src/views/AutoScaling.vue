<template>
  <div class="as">
    <div class="as-head">
      <div>
        <h2>弹性伸缩 AS</h2>
        <p>AS 与 ELB 是<strong>绑定关系</strong>，不是父子层级。伸缩组通过「后端服务器组」把扩容出来的 ECS 自动加入 ELB 后端，因此两者平级展示、各自独立。</p>
      </div>
      <a class="as-console" :href="consoleUrl" target="_blank" rel="noopener">前往华为云控制台 ↗</a>
    </div>

    <div class="as-bond">
      <div class="as-bond-step">
        <span class="as-bond-ico elb">ELB</span>
        <div><b>负载均衡器</b><small>监听器 → 后端服务器组</small></div>
      </div>
      <span class="as-bond-arrow">绑定 ⟷</span>
      <div class="as-bond-step">
        <span class="as-bond-ico pool">POOL</span>
        <div><b>后端服务器组</b><small>AS 扩容实例自动注册到这里</small></div>
      </div>
      <span class="as-bond-arrow">纳管 ⟷</span>
      <div class="as-bond-step">
        <span class="as-bond-ico as">AS</span>
        <div><b>弹性伸缩组</b><small>按流量 / CPU 策略增减 ECS</small></div>
      </div>
    </div>

    <div class="as-grid">
      <section class="as-card">
        <h3>绑定原理</h3>
        <ol>
          <li>弹性伸缩组配置「负载均衡 → 后端服务器组」；</li>
          <li>扩容时新建 ECS，AS 自动把它加入该后端组；</li>
          <li>ELB 监听器把流量分发到组内所有后端成员；</li>
          <li>缩容时 AS 先从后端组移除，再释放 ECS。</li>
        </ol>
        <p class="as-note">因此 AS 可以绑定 ELB，但在资源拓扑上它们没有层级关系；把 AS 塞进「ELB → 监听器 → 主机」链路里会误导。</p>
      </section>

      <section class="as-card">
        <h3>当前数据源状态</h3>
        <div class="as-status"><span class="as-dot"></span>只读权限策略未包含 AS（as:*:list/get）</div>
        <p>业务透视使用最小只读权限，当前仅授予 ECS / ELB / CES 的 list/get。要展示真实伸缩组、期望/最小/最大实例数，需要：</p>
        <ol>
          <li>为 AK 补充 <code>as:*:list</code>、<code>as:*:get</code>；</li>
          <li>接入 AS API <code>GET /autoscaling-api/v1/{project_id}/scaling_group</code>；</li>
          <li>通过后端组的 <code>loadbalancers</code> 字段把伸缩组与 ELB 关联。</li>
        </ol>
        <p class="as-note">在此之前，链路视图不再显示任何模拟的伸缩组数值，避免假数据。</p>
      </section>
    </div>

    <div class="as-jump">
      <div><b>需要查看真实伸缩组？</b><span>前往华为云弹性伸缩控制台，可查看组名、期望/最小/最大实例数与绑定的后端组。</span></div>
      <a class="as-console" :href="consoleUrl" target="_blank" rel="noopener">打开 AS 控制台 ↗</a>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { getHWConfigs, type HWCloudConfig } from '../api'

const configs = ref<HWCloudConfig[]>([])
const primary = computed(() => configs.value[0])
// 华为云控制台按区域/项目定位；project_id 仅用于拼接控制台 URL，不发送到第三方。
const consoleUrl = computed(() => {
  const region = primary.value?.region || 'cn-north-4'
  return `https://console.huaweicloud.com/as/?region=${encodeURIComponent(region)}`
})
onMounted(async () => {
  try { configs.value = (await getHWConfigs()).data.items || [] } catch { /* 无配置时仍给出通用控制台链接 */ }
})
</script>

<style scoped>
.as{--c-ink:#1f2329;--c-tert:#8a919e;--c-line:#e3e6eb;--c-accent:#2f6fed;--c-ok:#30a46c;color:var(--c-ink);max-width:1180px;padding:8px 0 24px}
.as-head{display:flex;justify-content:space-between;align-items:flex-start;gap:16px;margin-bottom:16px}
.as-head h2{font-size:18px;font-weight:600;margin:0 0 6px}
.as-head p{font-size:13px;color:var(--c-tert);line-height:20px;margin:0;max-width:820px}
.as-head strong{color:var(--c-accent)}
.as-console{display:inline-flex;align-items:center;gap:4px;white-space:nowrap;font-size:12px;color:#fff;background:var(--c-accent);border-radius:7px;padding:8px 13px;text-decoration:none;transition:opacity .15s}
.as-console:hover{opacity:.88}
.as-bond{display:flex;align-items:center;gap:14px;flex-wrap:wrap;background:#fff;border:1px solid var(--c-line);border-radius:12px;padding:16px 18px;margin-bottom:14px}
.as-bond-step{display:flex;align-items:center;gap:10px;min-width:0}
.as-bond-ico{width:40px;height:40px;flex:none;border-radius:10px;display:flex;align-items:center;justify-content:center;font-size:11px;font-weight:700;color:#fff}
.as-bond-ico.elb{background:var(--c-accent)}
.as-bond-ico.pool{background:#12a5a5}
.as-bond-ico.as{background:#8a7fc0}
.as-bond-step b{display:block;font-size:13px;font-weight:600;line-height:18px}
.as-bond-step small{display:block;font-size:11px;color:var(--c-tert)}
.as-bond-arrow{font-size:12px;color:var(--c-tert)}
.as-grid{display:grid;grid-template-columns:1fr 1fr;gap:14px;margin-bottom:14px}
.as-card{background:#fff;border:1px solid var(--c-line);border-radius:12px;padding:16px 18px}
.as-card h3{font-size:14px;font-weight:600;margin:0 0 10px}
.as-card ol{font-size:12px;line-height:20px;color:#565b66;margin:0;padding-left:20px}
.as-card p{font-size:12px;line-height:20px;color:var(--c-tert)}
.as-card code{background:#f4f5f7;border-radius:4px;padding:1px 5px;font-size:11px;color:#c7254e}
.as-note{margin-top:10px;border-left:3px solid var(--c-accent);background:#f2f6ff;border-radius:0 6px 6px 0;padding:7px 10px;color:#4a5261!important}
.as-status{display:flex;align-items:center;gap:7px;font-size:12px;color:var(--c-tert);margin-bottom:8px}
.as-dot{width:7px;height:7px;border-radius:50%;background:var(--c-ok)}
.as-jump{display:flex;justify-content:space-between;align-items:center;gap:16px;background:#fff;border:1px solid var(--c-line);border-radius:12px;padding:14px 18px}
.as-jump b{display:block;font-size:13px}
.as-jump span{font-size:12px;color:var(--c-tert)}
@media(max-width:900px){.as-grid{grid-template-columns:1fr}.as-head,.as-jump{flex-direction:column}}
</style>
