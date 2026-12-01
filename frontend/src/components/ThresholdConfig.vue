<template>
  <div class="th-wrap">
    <el-button size="small" plain @click="open = true">⚑ 异常阈值</el-button>
    <el-dialog v-model="open" title="异常阈值（应用内配置）" width="540px">
      <p class="th-tip">
        阈值仅用于业务透视页面的状态着色与逐层上透：主机 CPU/内存 → 监听器流量 → ELB → 顶层卡片。
        不调用华为云告警规则 API、不修改任何云资源；保存后立即生效。
      </p>
      <div class="th-grid">
        <div class="th-group">
          <div class="th-gtitle">监听器流量（MB/s）</div>
          <div class="th-row"><span>入网 高负载 / 严重</span>
            <el-input-number v-model="draft.inWarn" :min="0" :max="100000" size="small" controls-position="right" />
            <el-input-number v-model="draft.inCrit" :min="0" :max="100000" size="small" controls-position="right" />
          </div>
          <div class="th-row"><span>出网 高负载 / 严重</span>
            <el-input-number v-model="draft.outWarn" :min="0" :max="100000" size="small" controls-position="right" />
            <el-input-number v-model="draft.outCrit" :min="0" :max="100000" size="small" controls-position="right" />
          </div>
        </div>
        <div class="th-group">
          <div class="th-gtitle">ELB 流量环比（%，绝对值）</div>
          <div class="th-row"><span>突增/突降 高负载 / 严重</span>
            <el-input-number v-model="draft.changeWarn" :min="0" :max="10000" size="small" controls-position="right" />
            <el-input-number v-model="draft.changeCrit" :min="0" :max="10000" size="small" controls-position="right" />
          </div>
          <div class="th-hint">与所选基准同一时段比较（默认上周同日，可在顶部切换为昨日同期），±50% 高负载、±100% 异常为默认口径</div>
        </div>
        <div class="th-group">
          <div class="th-gtitle">ELB 带宽使用率（%）</div>
          <div class="th-row"><span>使用率高负载 / 严重</span>
            <el-input-number v-model="draft.usageWarn" :min="0" :max="100" size="small" controls-position="right" />
            <el-input-number v-model="draft.usageCrit" :min="0" :max="100" size="small" controls-position="right" />
          </div>
          <div class="th-row"><span>无规格时估算基准（Mbit/s）</span>
            <el-input-number v-model="draft.defaultBandwidthMbps" :min="1" :max="100000" size="small" controls-position="right" />
          </div>
          <div class="th-hint">华为云共享型 ELB 常不返回带宽规格，此时按此基准估算使用率</div>
        </div>
        <div class="th-group">
          <div class="th-gtitle">项目并发连接</div>
          <div class="th-row"><span>高负载 / 严重</span>
            <el-input-number v-model="draft.connWarn" :min="0" :max="10000000" size="small" controls-position="right" />
            <el-input-number v-model="draft.connCrit" :min="0" :max="10000000" size="small" controls-position="right" />
          </div>
        </div>
        <div class="th-group">
          <div class="th-gtitle">主机负载（%）</div>
          <div class="th-row"><span>CPU 高负载 / 严重</span>
            <el-input-number v-model="draft.cpuWarn" :min="0" :max="100" size="small" controls-position="right" />
            <el-input-number v-model="draft.cpuCrit" :min="0" :max="100" size="small" controls-position="right" />
          </div>
          <div class="th-row"><span>内存 高负载 / 严重</span>
            <el-input-number v-model="draft.memWarn" :min="0" :max="100" size="small" controls-position="right" />
            <el-input-number v-model="draft.memCrit" :min="0" :max="100" size="small" controls-position="right" />
          </div>
        </div>
      </div>
      <template #footer>
        <el-button size="small" @click="reset">恢复默认</el-button>
        <el-button size="small" @click="open = false">取消</el-button>
        <el-button size="small" type="primary" @click="submit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { ElMessage } from 'element-plus'
import { DEFAULT_THRESHOLDS, loadThresholds, saveThresholds, type AlertThresholds } from '../utils/thresholds'

const emit = defineEmits<{ (e: 'change', value: AlertThresholds): void }>()
const open = ref(false)
const draft = ref<AlertThresholds>(loadThresholds())

function submit() {
  const t = draft.value
  // 纠正阈值倒置，避免出现「严重」比「高负载」更难触发的配置错误。
  if (t.inCrit < t.inWarn) t.inCrit = t.inWarn
  if (t.outCrit < t.outWarn) t.outCrit = t.outWarn
  if (t.changeCrit < t.changeWarn) t.changeCrit = t.changeWarn
  if (t.usageCrit < t.usageWarn) t.usageCrit = t.usageWarn
  if (t.connCrit < t.connWarn) t.connCrit = t.connWarn
  if (t.cpuCrit < t.cpuWarn) t.cpuCrit = t.cpuWarn
  if (t.memCrit < t.memWarn) t.memCrit = t.memWarn
  saveThresholds(t)
  emit('change', { ...t })
  open.value = false
  ElMessage.success('阈值已保存，状态正在重新计算')
}

function reset() {
  draft.value = { ...DEFAULT_THRESHOLDS }
}
</script>

<style scoped>
.th-tip{font-size:12px;line-height:19px;color:var(--c-sub);margin:0 0 12px}
.th-grid{display:grid;gap:10px}
.th-group{border:1px solid var(--c-border);border-radius:8px;padding:10px 12px;background:var(--c-muted)}
.th-gtitle{font-size:12px;font-weight:600;margin-bottom:8px}
.th-row{display:flex;align-items:center;gap:8px;font-size:12px;color:var(--c-sub);margin:5px 0}
.th-row span{flex:1}
.th-hint{font-size:11px;color:#8a919e;margin-top:2px}
</style>
