<template>
  <div class="page-container">
    <div class="page-header">
      <h2><el-icon><Files /></el-icon> 聚合通知规则</h2>
      <p>把短时间内的同类告警合并成一张卡片推送，避免逐条刷屏；AI 根因分析按规则独立开关，关闭时零 token 消耗</p>
    </div>

    <!-- 工作原理说明 -->
    <div class="section-card" style="margin-bottom: 16px;">
      <div class="webhook-guide">
        <el-icon :size="16" color="var(--cyan)"><Promotion /></el-icon>
        <div class="guide-text">
          <span>工作流程：</span>
          <code>n9e webhook → 规则匹配 → 窗口聚合 → 一张卡片 → 渠道适配器</code>
          <span class="guide-hint">命中规则的告警会进入聚合窗口，到期后合并推送；未命中任何规则的告警仍按告警源的原设置逐条通知/AI 分析。</span>
        </div>
      </div>
    </div>

    <div class="section-card">
      <div class="section-header">
        <h3><el-icon :size="16" :color="getCssVar('--cyan')"><List /></el-icon> 规则列表</h3>
        <div class="action-bar">
          <el-button plain @click="fetchData"><el-icon><Refresh /></el-icon> 刷新</el-button>
          <el-button type="primary" @click="openCreate"><el-icon><Plus /></el-icon> 新增规则</el-button>
        </div>
      </div>

      <el-table :data="rules" v-loading="loading" stripe>
        <el-table-column prop="name" label="规则名称" min-width="170">
          <template #default="{ row }">
            <span :style="{ fontWeight: 600, color: row.enabled ? 'var(--text-primary)' : 'var(--text-tertiary)', textDecoration: row.enabled ? 'none' : 'line-through' }">{{ row.name }}</span>
          </template>
        </el-table-column>
        <el-table-column label="匹配范围" min-width="220">
          <template #default="{ row }">
            <div style="font-size: 12px; line-height: 1.7; color: var(--text-secondary);">
              <div>告警源：<span style="color: var(--text-primary);">{{ sourceLabel(row.source_ids) }}</span></div>
              <div>规则名关键词：<code>{{ row.rule_name_pattern || '全部' }}</code> · 级别：<span style="color: var(--text-primary);">{{ severityLabel(row.severity_filter) }}</span></div>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="聚合维度" min-width="160">
          <template #default="{ row }">
            <div style="font-size: 12px;">
              <div style="color: var(--text-primary);">{{ row.group_by || 'alertname' }}</div>
              <div style="color: var(--text-tertiary);">窗口 {{ windowLabel(row.window_seconds) }}</div>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="通知渠道" min-width="180">
          <template #default="{ row }">
            <div style="display: flex; flex-wrap: wrap; gap: 4px;">
              <template v-if="channelIds(row.channel_ids).length">
                <el-tag v-for="cid in channelIds(row.channel_ids)" :key="cid" size="small" :style="channelStyle(cid)">{{ channelName(cid) }}</el-tag>
              </template>
              <el-tag v-else size="small" type="info">全部启用渠道</el-tag>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="开关" width="150" align="center">
          <template #default="{ row }">
            <div class="switch-group">
              <div class="switch-row">
                <el-switch :model-value="!!row.enabled" size="small" @change="toggleField(row, 'enabled', $event)" />
                <span class="switch-label" :class="{ off: !row.enabled }">启用</span>
              </div>
              <div class="switch-row">
                <el-switch :model-value="!!row.ai_analysis_enabled" size="small" @change="toggleField(row, 'ai_analysis_enabled', $event)" />
                <span class="switch-label" :class="{ off: !row.ai_analysis_enabled }">AI 分析</span>
              </div>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="140" align="center">
          <template #default="{ row }">
            <el-button size="small" text @click="openEdit(row)"><el-icon><Edit /></el-icon> 编辑</el-button>
            <el-button size="small" text type="danger" @click="doDelete(row)"><el-icon><Delete /></el-icon></el-button>
          </template>
        </el-table-column>
        <template #empty>
          <div style="padding: 30px; color: var(--text-tertiary);">暂无规则，点击右上角「新增规则」创建第一条聚合通知规则</div>
        </template>
      </el-table>
    </div>

    <el-dialog v-model="dialogVisible" :title="form.id ? '编辑聚合通知规则' : '新增聚合通知规则'" width="680" :close-on-click-modal="false">
      <el-form label-width="140px" style="padding-right: 12px;">
        <el-form-item label="规则名称" required>
          <el-input v-model="form.name" placeholder="如：n9e 生产告警聚合" maxlength="100" />
        </el-form-item>
        <el-form-item label="启用规则">
          <el-switch v-model="form.enabled" />
        </el-form-item>

        <div class="form-section-title">匹配范围</div>
        <el-form-item label="告警源">
          <el-select v-model="form.source_ids_arr" multiple collapse-tags collapse-tags-tooltip placeholder="全部告警源" style="width: 100%;">
            <el-option v-for="s in sources" :key="s.id" :label="s.name" :value="String(s.id)" />
          </el-select>
          <div class="form-tip">留空表示匹配所有启用的告警源</div>
        </el-form-item>
        <el-form-item label="规则名关键词">
          <el-input v-model="form.rule_name_pattern" placeholder="子串匹配，如 CPU / 超时；留空=全部规则" maxlength="300" />
        </el-form-item>
        <el-form-item label="告警级别">
          <el-select v-model="form.severity_filter_arr" multiple collapse-tags placeholder="全部级别" style="width: 100%;">
            <el-option label="致命 critical" value="critical" />
            <el-option label="警告 warning" value="warning" />
            <el-option label="信息 info" value="info" />
            <el-option label="正常 normal" value="normal" />
          </el-select>
          <div class="form-tip">留空表示匹配所有级别</div>
        </el-form-item>

        <div class="form-section-title">聚合设置</div>
        <el-form-item label="聚合维度">
          <el-select v-model="form.group_by_arr" multiple collapse-tags collapse-tags-tooltip style="width: 100%;">
            <el-option label="告警名 alertname" value="alertname" />
            <el-option label="级别 severity" value="severity" />
            <el-option label="来源 source" value="source" />
            <el-option label="实例 instance" value="instance" />
          </el-select>
          <div class="form-tip">按选中的维度分组；默认按告警名，同名的不同实例会合并到一张卡片</div>
        </el-form-item>
        <el-form-item label="聚合窗口">
          <el-input-number v-model="form.window_seconds" :min="10" :max="3600" :step="30" />
          <span style="margin-left: 10px; color: var(--text-tertiary); font-size: 12px;">秒（默认 120）</span>
        </el-form-item>

        <div class="form-section-title">推送与 AI</div>
        <el-form-item label="通知渠道">
          <el-select v-model="form.channel_ids_arr" multiple collapse-tags collapse-tags-tooltip placeholder="全部启用渠道" style="width: 100%;">
            <el-option v-for="c in channels" :key="c.id" :label="`${c.name}（${channelTypeLabel(c.channel_type)}）`" :value="String(c.id)" />
          </el-select>
          <div class="form-tip">留空表示推送到所有启用的通知渠道；飞书走互动卡片，钉钉/企微/Webhook 走文本</div>
        </el-form-item>
        <el-form-item label="AI 根因分析">
          <el-switch v-model="form.ai_analysis_enabled" />
          <span style="margin-left: 10px; color: var(--text-tertiary); font-size: 12px;">开启后窗口到期时对整批告警做一次 AI 分析并附在卡片中</span>
        </el-form-item>
        <div v-if="form.ai_analysis_enabled" class="ai-cost-tip">
          提示：开启后每批聚合告警会产生一次 AI 调用（有 token 消耗）；关闭则纯聚合展示，不产生任何 token。
        </div>
      </el-form>
      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="doSave">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, reactive, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Files, List, Plus, Refresh, Edit, Delete, Promotion } from '@element-plus/icons-vue'
import {
  getAggregationNotifyRules, createAggregationNotifyRule, updateAggregationNotifyRule, deleteAggregationNotifyRule,
  getAlertSources, getAllNotifications,
} from '../api'
import type { AggregationNotifyRule, ExternalAlertSource } from '../types/alerting'
import type { NotificationChannel } from '../types'

const rules = ref<AggregationNotifyRule[]>([])
const sources = ref<ExternalAlertSource[]>([])
const channels = ref<NotificationChannel[]>([])
const loading = ref(false)
const saving = ref(false)
const dialogVisible = ref(false)

const emptyForm = () => ({
  id: 0, name: '', enabled: true,
  source_ids_arr: [] as string[], channel_ids_arr: [] as string[],
  severity_filter_arr: [] as string[], group_by_arr: ['alertname'] as string[],
  window_seconds: 120, rule_name_pattern: '', ai_analysis_enabled: false,
})
const form = reactive(emptyForm())

function getCssVar(name: string) {
  return getComputedStyle(document.documentElement).getPropertyValue(name)
}

async function fetchData() {
  loading.value = true
  try {
    const [r, s, c] = await Promise.all([
      getAggregationNotifyRules(), getAlertSources(), getAllNotifications(),
    ])
    rules.value = r.data
    sources.value = s.data
    channels.value = c.data
  } finally {
    loading.value = false
  }
}

function openCreate() {
  Object.assign(form, emptyForm())
  dialogVisible.value = true
}

function openEdit(row: AggregationNotifyRule) {
  Object.assign(form, {
    id: row.id || 0, name: row.name, enabled: row.enabled,
    source_ids_arr: splitCSV(row.source_ids),
    channel_ids_arr: splitCSV(row.channel_ids),
    severity_filter_arr: splitCSV(row.severity_filter),
    group_by_arr: splitCSV(row.group_by).length ? splitCSV(row.group_by) : ['alertname'],
    window_seconds: row.window_seconds || 120,
    rule_name_pattern: row.rule_name_pattern || '',
    ai_analysis_enabled: !!row.ai_analysis_enabled,
  })
  dialogVisible.value = true
}

async function doSave() {
  if (!form.name.trim()) {
    ElMessage.warning('请填写规则名称')
    return
  }
  saving.value = true
  const payload: AggregationNotifyRule = {
    name: form.name.trim(), enabled: form.enabled,
    source_ids: form.source_ids_arr.join(','), channel_ids: form.channel_ids_arr.join(','),
    severity_filter: form.severity_filter_arr.join(','), group_by: form.group_by_arr.join(',') || 'alertname',
    window_seconds: form.window_seconds, rule_name_pattern: form.rule_name_pattern.trim(),
    ai_analysis_enabled: form.ai_analysis_enabled,
  }
  try {
    if (form.id) {
      await updateAggregationNotifyRule(form.id, payload)
      ElMessage.success('已更新')
    } else {
      await createAggregationNotifyRule(payload)
      ElMessage.success('已创建')
    }
    dialogVisible.value = false
    await fetchData()
  } finally {
    saving.value = false
  }
}

async function toggleField(row: AggregationNotifyRule, field: 'enabled' | 'ai_analysis_enabled', value: any) {
  // 后端 PUT 是全量更新，必须带完整对象，否则其他字段被零值覆盖
  const payload: AggregationNotifyRule = { ...row, [field]: !!value }
  try {
    await updateAggregationNotifyRule(row.id!, payload)
    ;(row as any)[field] = !!value
    ElMessage.success('已保存')
  } catch {
    await fetchData()
  }
}

async function doDelete(row: AggregationNotifyRule) {
  await ElMessageBox.confirm(`确认删除规则「${row.name}」？`, '提示', { type: 'warning' })
  await deleteAggregationNotifyRule(row.id!)
  ElMessage.success('已删除')
  await fetchData()
}

function splitCSV(s?: string): string[] {
  return (s || '').split(',').map(v => v.trim()).filter(Boolean)
}
function sourceLabel(ids?: string) {
  const arr = splitCSV(ids)
  if (!arr.length) return '全部告警源'
  return arr.map(id => sources.value.find(s => String(s.id) === id)?.name || `#${id}`).join('、')
}
function channelIds(s?: string): string[] { return splitCSV(s) }
function channelName(id: string) { return channels.value.find(c => String(c.id) === id)?.name || `#${id}` }
function channelTypeLabel(t: string) {
  return ({ wechat_work: '企微机器人', wechat_app: '企微应用', dingtalk: '钉钉', feishu: '飞书', email: '邮件', webhook: 'Webhook' } as Record<string, string>)[t] || t
}
function channelStyle(id: string) {
  const c = channels.value.find(x => String(x.id) === id)
  const bg: Record<string, string> = { feishu: 'rgba(83,119,241,0.12)', dingtalk: 'rgba(0,150,255,0.12)', wechat_work: 'rgba(81,179,80,0.12)', webhook: 'rgba(139,92,246,0.12)' }
  const fg: Record<string, string> = { feishu: '#5377f1', dingtalk: '#0096ff', wechat_work: '#51b350', webhook: '#a78bfa' }
  const t = c?.channel_type || ''
  return { background: bg[t] || 'rgba(128,128,128,0.12)', color: fg[t] || '#888', border: 'none' }
}
function severityLabel(s?: string) {
  const arr = splitCSV(s)
  if (!arr.length) return '全部'
  const map: Record<string, string> = { critical: '致命', warning: '警告', info: '信息', normal: '正常' }
  return arr.map(v => map[v] || v).join('/')
}
function windowLabel(sec?: number) {
  const n = sec || 120
  return n >= 60 ? `${Math.round(n / 60)} 分钟` : `${n} 秒`
}

onMounted(fetchData)
</script>

<style scoped>
.form-tip { font-size: 12px; color: var(--text-tertiary); line-height: 1.6; margin-top: 4px; }
.form-section-title { font-size: 13px; font-weight: 600; color: var(--cyan); margin: 12px 0 8px 140px; padding-bottom: 6px; border-bottom: 1px solid var(--border); }
.ai-cost-tip { margin-left: 140px; margin-top: -8px; padding: 8px 12px; font-size: 12px; line-height: 1.6; color: #d97706; background: rgba(217,119,6,0.08); border-left: 3px solid #d97706; border-radius: 4px; }
.webhook-guide { display: flex; align-items: flex-start; gap: 10px; font-size: 13px; }
.guide-text { flex: 1; color: var(--text-secondary); line-height: 1.8; }
.guide-text code { color: var(--cyan); background: rgba(0,0,0,0.2); padding: 1px 6px; border-radius: 3px; font-size: 12px; }
.guide-hint { display: block; color: var(--text-tertiary); font-size: 12px; margin-top: 2px; }
</style>
