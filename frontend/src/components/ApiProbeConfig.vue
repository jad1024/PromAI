<template>
  <div class="pc">
    <button class="pc-trigger" @click="show">
      <span>⚙ API 探测配置</span>
      <span class="pc-count">{{ tasks.length }}</span>
    </button>

    <div v-if="open" class="pc-mask" @click.self="close">
      <div class="pc-dialog">
        <div class="pc-head">
          <div>
            <div class="pc-h1">业务 API 探测配置</div>
            <div class="pc-h2">按业务任务配置 · 先选探测类型再选对应资源 · 动态目标扩缩容自动生效</div>
          </div>
          <button class="pc-x" @click="close" title="关闭">×</button>
        </div>

        <div class="pc-body">
          <aside class="pc-side">
            <div class="pc-side-t">业务探测任务 <span>{{ tasks.length }}</span></div>
            <button class="pc-new" @click="createTask">＋ 新建业务任务</button>
            <button
              v-for="t in tasks" :key="t.key"
              class="pc-l" :class="{ on: selKey === t.key }"
              @click="select(t)"
            >
              <span class="pc-ln">{{ t.name }}</span>
              <span class="pc-lp">{{ typeShort(t.targetType) }} · {{ resourceLabel(t) }}</span>
              <span class="pc-la">{{ (t.configs || []).length }} API</span>
              <span v-if="isBiz(t.key)" class="pc-tag-biz">独立</span>
            </button>
            <div class="pc-side-t pc-side-t2">说明</div>
            <div class="pc-side-hint">每个业务任务独立配置探测目标与 API，互不干扰。「ECS 标签」「AS 伸缩组」每轮探测前自动解析当前全部机器，扩缩容无需重配。</div>
          </aside>

          <main class="pc-main">
            <template v-if="draft">
              <!-- 第一步：业务名称 -->
              <div class="pc-step">
                <span class="pc-step-n">1</span>
                <div class="pc-step-body">
                  <div class="pc-step-t">业务名称</div>
                  <div class="pc-dyn-row">
                    <input v-model="draft.name" class="pc-name" placeholder="如 广告行情 API / 网关下单 API" maxlength="60" />
                    <span class="pc-hint-inline">{{ isBiz(draft.key) ? '独立业务任务，结果只在探测面板展示' : '绑定后端组的存量任务，结果同时回写灭火图' }}</span>
                  </div>
                </div>
              </div>

              <!-- 第二步：探测类型（卡片） -->
              <div class="pc-step">
                <span class="pc-step-n">2</span>
                <div class="pc-step-body">
                  <div class="pc-step-t">探测目标类型 <span class="pc-step-sub">先选类型，再选对应资源</span></div>
                  <div class="pc-types">
                    <button class="pc-type-card" :class="{ on: draft.targetType === 'domain' }" @click="setType('domain')">
                      <b>公网域名</b><span>经 ELB 入口 · HTTPS</span>
                    </button>
                    <button class="pc-type-card" :class="{ on: draft.targetType === 'internal' }" @click="setType('internal')">
                      <b>内网单机</b><span>固定 IP · HTTP</span>
                    </button>
                    <button class="pc-type-card" :class="{ on: draft.targetType === 'ecs_tag' }" @click="setType('ecs_tag')">
                      <b>ECS 标签</b><span>动态 · 扩缩容自动</span>
                    </button>
                    <button class="pc-type-card" :class="{ on: draft.targetType === 'as_group' }" @click="setType('as_group')">
                      <b>AS 伸缩组</b><span>动态 · 扩缩容自动</span>
                    </button>
                  </div>
                </div>
              </div>

              <!-- 第三步：按类型列资源（动态目标独立成区） -->
              <div class="pc-step">
                <span class="pc-step-n">3</span>
                <div class="pc-step-body">
                  <div class="pc-step-t">探测资源 <span class="pc-step-sub">{{ typeHint }}</span></div>

                  <!-- 公网域名 -->
                  <div v-if="draft.targetType === 'domain'" class="pc-res">
                    <div class="pc-res-row">
                      <label>公网域名</label>
                      <input v-model="draft.target" class="pc-input" placeholder="https://quote.example.com" spellcheck="false" />
                    </div>
                    <div class="pc-res-hint">填公网域名或 https 地址，不要直接填裸 IP。探测经 ELB 入口进入。</div>
                  </div>

                  <!-- 内网单机 -->
                  <div v-if="draft.targetType === 'internal'" class="pc-res">
                    <div class="pc-res-row">
                      <label>内网目标</label>
                      <input v-model="draft.target" class="pc-input" placeholder="10.8.1.10:8080" spellcheck="false" />
                    </div>
                    <div class="pc-res-hint">填单个机器的私网 IP:端口 / 内网域名。可从下方主机列表点选。</div>
                    <div class="pc-src">
                      <button class="pc-src-tab" :class="{ on: hostSource === 'ecs' }" @click="hostSource = 'ecs'">全部 ECS / AS 主机 ({{ allHosts.length }})</button>
                      <button v-if="poolMembers.length" class="pc-src-tab" :class="{ on: hostSource === 'pool' }" @click="hostSource = 'pool'">后端组成员 ({{ poolMembers.length }})</button>
                    </div>
                    <div v-if="hostSource === 'ecs'" class="pc-members">
                      <input v-model="hostQuery" class="pc-host-q" placeholder="按主机名 / 私网 IP 搜索" />
                      <div class="pc-members-list">
                        <button v-for="m in filteredAllHosts" :key="m.id" class="pc-member" @click="draft.target = internalURL(m)">
                          <b>{{ m.name || m.address }}</b><span>{{ m.address }}{{ m.port ? ':' + m.port : '' }}</span>
                        </button>
                      </div>
                      <div v-if="!filteredAllHosts.length" class="pc-members-empty">没有匹配的 ECS 主机，可手动填写内网 IP:端口</div>
                    </div>
                    <div v-else-if="poolMembers.length" class="pc-members">
                      <div class="pc-members-list">
                        <button v-for="m in poolMembers" :key="m.id" class="pc-member" @click="draft.target = internalURL(m)">
                          <b>{{ m.name || m.address }}</b><span>{{ m.address }}:{{ m.port }}</span>
                        </button>
                      </div>
                    </div>
                  </div>

                  <!-- ECS 标签（动态） -->
                  <div v-if="draft.targetType === 'ecs_tag'" class="pc-dyn">
                    <div class="pc-dyn-t">ECS 标签规则 <span>每轮从全部 ECS 里匹配带该标签的 ACTIVE 主机</span></div>
                    <div class="pc-dyn-row">
                      <label>标签键</label>
                      <select v-model="draft.tagKey" class="pc-type">
                        <option value="">选择标签键</option>
                        <option v-for="k in tagKeys" :key="k" :value="k">{{ k }}</option>
                      </select>
                      <label>标签值</label>
                      <select v-model="draft.tagValue" class="pc-type">
                        <option value="">选择标签值</option>
                        <option v-for="v in tagValues" :key="v" :value="v">{{ v }}</option>
                      </select>
                      <label>业务端口</label>
                      <input v-model.number="draft.targetPort" type="number" min="1" max="65535" class="pc-port" />
                    </div>
                    <div class="pc-dyn-match">当前匹配 <b>{{ matchedHosts }}</b> 台主机 · 探测 http://私网IP:{{ draft.targetPort || 80 }}
                      <span v-if="catalogError || catalog.ecs_error" class="pc-dyn-err"> · {{ catalogError || catalog.ecs_error }}</span>
                      <span v-else-if="!catalog.tags.length"> · 当前账号下 ACTIVE ECS 未发现任何标签，请先在 ECS 控制台为实例打标签</span>
                    </div>
                  </div>

                  <!-- AS 伸缩组（动态） -->
                  <div v-if="draft.targetType === 'as_group'" class="pc-dyn">
                    <div class="pc-dyn-t">AS 伸缩组 <span>每轮查询组内 INSERVICE/NORMAL 实例，扩缩容自动生效</span></div>
                    <div class="pc-dyn-row">
                      <label>筛选伸缩组</label>
                      <input v-model="asGroupQuery" class="pc-group-q" placeholder="输入名称/ID 过滤伸缩组" />
                      <label>业务端口</label>
                      <input v-model.number="draft.targetPort" type="number" min="1" max="65535" class="pc-port" />
                    </div>
                    <div class="pc-dyn-row">
                      <label>伸缩组</label>
                      <select v-model="draft.asGroupID" class="pc-type pc-group" size="4">
                        <option value="">选择伸缩组</option>
                        <option v-for="g in filteredGroups" :key="g.id" :value="g.id">{{ g.name }} · {{ g.count }} 台 · {{ g.status }}</option>
                      </select>
                    </div>
                    <div v-if="catalog.groups.length && !filteredGroups.length" class="pc-dyn-match">没有匹配的伸缩组，请调整筛选条件</div>
                    <div class="pc-dyn-match">当前组内 <b>{{ groupMatched }}</b> 台实例 · 探测 http://组内实例私网IP:{{ draft.targetPort || 80 }}
                      <span v-if="catalog.as_error" class="pc-dyn-err"> · {{ catalog.as_error }}</span>
                      <span v-else-if="!catalog.groups.length"> · 未查到伸缩组，请确认 AK 具备 AS 只读权限（见下方策略）</span>
                    </div>
                    <div class="pc-iam">
                      <b>最小 AS 只读 IAM 策略</b>（当前 AK 无 AS 权限时，在 IAM 控制台授予）
                      <code>as:scalingGroup:list, as:scalingGroup:listInstances, as:instances:list</code>
                    </div>
                  </div>
                </div>
              </div>

              <!-- 第四步：URI + API -->
              <div class="pc-step">
                <span class="pc-step-n">4</span>
                <div class="pc-step-body">
                  <div class="pc-step-t">探测项 <span class="pc-step-sub">URI 前缀（各 API 共享的路径）+ 每个 API 的相对路径</span></div>
                  <div class="pc-dyn-row">
                    <label>URI 前缀</label>
                    <input v-model="draft.uriPrefix" class="pc-input" placeholder="/Advertising/test" spellcheck="false" />
                  </div>
                  <div class="pc-uri-hint">
                    完整地址 = <b>探测资源</b> + <b>URI 前缀</b> + <b>相对路径</b>。例如要探测
                    <code>http://adv.sojex.net/Advertising/test/monitorApi</code>：探测资源填
                    <code>http://adv.sojex.net</code>，URI 前缀填 <code>/Advertising/test</code>，相对路径填 <code>/monitorApi</code>。
                    若多个 API 路径没有公共前缀，URI 前缀可留空，把完整路径写进相对路径。
                  </div>
                  <div class="pc-table-wrap">
                    <table>
                      <thead>
                        <tr>
                          <th>API 名称</th><th>方法</th><th>相对路径</th>
                          <th>期望码</th><th>超时(ms)</th><th>启用</th><th></th>
                        </tr>
                      </thead>
                      <tbody>
                        <tr v-for="(r, i) in draft.configs" :key="i">
                          <td><input v-model="r.name" placeholder="如 行情快照查询" /></td>
                          <td><select v-model="r.method"><option v-for="m in methods" :key="m">{{ m }}</option></select></td>
                          <td><input v-model="r.relPath" placeholder="/snapshot" spellcheck="false" /></td>
                          <td><input v-model.number="r.expect" type="number" min="100" max="599" /></td>
                          <td><input v-model.number="r.timeout" type="number" min="100" step="100" /></td>
                          <td class="pc-check"><input v-model="r.enabled" type="checkbox" /></td>
                          <td><button class="pc-del" @click="draft.configs.splice(i, 1)" title="删除">✕</button></td>
                        </tr>
                      </tbody>
                    </table>
                    <button class="pc-add" @click="add">+ 新增 API</button>
                  </div>
                </div>
              </div>

              <div class="pc-preview">
                <div class="pc-preview-t">完整探测路径预览</div>
                <div v-for="(r, i) in enabledRows" :key="i" class="pc-preview-row">
                  <span class="pc-method" :class="r.method.toLowerCase()">{{ r.method }}</span>
                  <code>{{ previewTarget }}{{ (draft.uriPrefix || '').trim() }}{{ r.relPath }}</code>
                  <span class="pc-preview-meta">{{ typeLabel }} · 期望 {{ r.expect }} · 超时 {{ r.timeout }}ms</span>
                </div>
                <div v-if="!enabledRows.length" class="pc-preview-empty">没有启用的探测项</div>
              </div>
            </template>
            <div v-else class="pc-placeholder">← 点击左侧「新建业务任务」或选择一个任务开始配置</div>
          </main>
        </div>

        <div class="pc-foot">
          <button v-if="draft && !isBiz(draft.key)" class="pc-unbind" @click="unbind">解除后端组绑定（转为独立任务）</button>
          <button v-else-if="draft" class="pc-del-task" @click="removeTask">删除此业务任务</button>
          <span class="pc-foot-tip">保存后立即触发一轮拨测；结果在「业务 API 探测」面板展示</span>
          <button class="pc-cancel" @click="close">取消</button>
          <button class="pc-save" @click="save" :disabled="!canSave">保存配置</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import type { FiremapNode, ApiProbeConfig, ProbeTargetType, ProbeMember } from '../types/firemap'
import { getProbeConfigs, deleteProbeConfig, getProbeTargets, type ProbeConfigGroup, type ProbeTargetCatalog } from '../api'

const props = defineProps<{ nodes: FiremapNode[]; allHosts?: ProbeMember[]; configId?: number }>()
const emit = defineEmits<{
  (e: 'save', payload: {
    key: string; name: string; project: string; elb: string
    targetType: ProbeTargetType; target: string; uriPrefix: string
    tagKey: string; tagValue: string; asGroupID: string; asGroupName: string; targetPort: number
    configs: ApiProbeConfig[]
  }): void
  (e: 'changed'): void
}>()

const methods = ['GET', 'POST', 'PUT', 'DELETE']
const open = ref(false)
const selKey = ref('')
const draft = ref<Task | null>(null)
const tasks = ref<Task[]>([])
const hostSource = ref<'ecs' | 'pool'>('ecs')
const hostQuery = ref('')
const asGroupQuery = ref('')
const catalog = ref<ProbeTargetCatalog>({ tags: [], groups: [], ecs_error: '', as_error: '' })
const catalogError = ref('')

interface Task {
  key: string; name: string; project: string; elb: string
  targetType: ProbeTargetType; target: string; uriPrefix: string
  tagKey: string; tagValue: string; asGroupID: string; asGroupName: string; targetPort: number
  configs: ApiProbeConfig[]
}

function isBiz(key: string) { return key.startsWith('biz:') }
function typeShort(t: ProbeTargetType) {
  return ({ domain: '公网域名', internal: '内网单机', ecs_tag: 'ECS标签', as_group: 'AS伸缩组' } as Record<ProbeTargetType, string>)[t] || t
}
function resourceLabel(t: Task) {
  if (t.targetType === 'ecs_tag') return `${t.tagKey}=${t.tagValue}`
  if (t.targetType === 'as_group') return t.asGroupName || t.asGroupID
  return t.target || '未填目标'
}

const tagKeys = computed(() => Array.from(new Set(catalog.value.tags.map(t => t.key))).sort())
const tagValues = computed(() => catalog.value.tags.filter(t => !draft.value || !draft.value.tagKey || t.key === draft.value.tagKey).map(t => t.value))
const matchedHosts = computed(() => draft.value
  ? (catalog.value.tags.find(t => t.key === draft.value!.tagKey && t.value === draft.value!.tagValue)?.count || 0) : 0)
const groupMatched = computed(() => draft.value
  ? (catalog.value.groups.find(g => g.id === draft.value!.asGroupID)?.count || 0) : 0)
const filteredGroups = computed(() => {
  const q = asGroupQuery.value.trim().toLowerCase()
  if (!q) return catalog.value.groups
  return catalog.value.groups.filter(g =>
    (g.name || '').toLowerCase().includes(q) || (g.id || '').toLowerCase().includes(q))
})
const typeLabel = computed(() => draft.value ? ({
  domain: '公网域名', internal: '内网单机', ecs_tag: 'ECS标签动态', as_group: 'AS伸缩组动态',
}[draft.value.targetType] || draft.value.targetType) : '')
const typeHint = computed(() => draft.value ? ({
  domain: '通过公网域名访问 ELB 入口',
  internal: '直接拨测一台内网机器，不经 ELB',
  ecs_tag: '按 ECS 标签匹配全部 ACTIVE 主机，扩缩容自动生效',
  as_group: '查询伸缩组当前实例，扩缩容自动生效',
}[draft.value.targetType] || '') : '')
const previewTarget = computed(() => {
  if (!draft.value) return ''
  if (draft.value.targetType === 'ecs_tag') return `http://<匹配主机>:${draft.value.targetPort || 80}`
  if (draft.value.targetType === 'as_group') return `http://<组内实例>:${draft.value.targetPort || 80}`
  return draft.value.target || '未填目标'
})
const enabledRows = computed(() => (draft.value?.configs || []).filter(r => r.enabled && r.name.trim()))
const canSave = computed(() => {
  const d = draft.value
  if (!d || !d.name.trim()) return false
  if (d.targetType === 'domain' || d.targetType === 'internal') return !!d.target.trim()
  if (d.targetType === 'ecs_tag') return !!d.tagKey && !!d.tagValue
  if (d.targetType === 'as_group') return !!d.asGroupID
  return false
})

const allHosts = computed<ProbeMember[]>(() => props.allHosts || [])
const filteredAllHosts = computed(() => {
  const q = hostQuery.value.trim().toLowerCase()
  const list = allHosts.value.filter(m => m.address)
  if (!q) return list
  return list.filter(m => (m.name || '').toLowerCase().includes(q) || m.address.includes(q))
})
// 编辑存量后端组任务时，提供该组成员作为快捷点选来源。
const poolMembers = computed<ProbeMember[]>(() => {
  if (!draft.value || isBiz(draft.value.key)) return []
  const node = props.nodes.find(n => n.key === draft.value!.key)
  return (node?.members || []) as ProbeMember[]
})

function internalURL(m: ProbeMember): string {
  if (/^https?:\/\//i.test(m.address)) return m.address
  return `http://${m.address}${m.port ? ':' + m.port : ''}`
}

async function loadTasks() {
  try {
    const r = await getProbeConfigs()
    tasks.value = (r.data.items || []).map(g => fromGroup(g))
  } catch {
    tasks.value = []
  }
}
function fromGroup(g: ProbeConfigGroup): Task {
  return {
    key: g.pool_key || g.listener_key || '', name: g.pool_name || g.listener_name || '未命名任务',
    project: g.project || '', elb: g.elb || '',
    targetType: (g.target_type || 'domain') as ProbeTargetType, target: g.target || '', uriPrefix: g.uri_prefix || '',
    tagKey: g.tag_key || '', tagValue: g.tag_value || '',
    asGroupID: g.as_group_id || '', asGroupName: g.as_group_name || '', targetPort: g.target_port || 80,
    configs: g.configs.map(c => ({ name: c.name, method: c.method, relPath: c.rel_path, expect: c.expect, timeout: c.timeout, enabled: c.enabled })),
  }
}

async function loadCatalog() {
  try {
    const r = await getProbeTargets(props.configId || 0)
    catalog.value = r.data
    catalogError.value = ''
  } catch (e: any) {
    catalog.value = { tags: [], groups: [], ecs_error: '', as_error: '' }
    catalogError.value = e?.response?.data?.error || '动态目标目录加载失败，请检查华为云配置'
  }
}
watch(() => props.configId, () => { if (open.value) void loadCatalog() })

function setType(t: ProbeTargetType) {
  if (!draft.value) return
  draft.value.targetType = t
  if (t === 'ecs_tag' || t === 'as_group') { draft.value.targetPort = draft.value.targetPort || 80 }
}
function select(t: Task) {
  selKey.value = t.key
  draft.value = JSON.parse(JSON.stringify(t)) as Task
  hostSource.value = 'ecs'
  void loadCatalog()
}
function createTask() {
  const t: Task = {
    key: 'biz:' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6),
    name: '', project: '', elb: '', targetType: 'domain', target: '', uriPrefix: '',
    tagKey: '', tagValue: '', asGroupID: '', asGroupName: '', targetPort: 80,
    configs: [{ name: '', method: 'GET', relPath: '', expect: 200, timeout: 5000, enabled: true }],
  }
  selKey.value = t.key
  draft.value = t
  void loadCatalog()
}
function add() {
  draft.value?.configs.push({ name: '', method: 'GET', relPath: '', expect: 200, timeout: 5000, enabled: true })
}
async function show() {
  open.value = true
  await loadTasks()
  if (tasks.value.length) select(tasks.value[0])
  await loadCatalog()
}
function close() { open.value = false }

async function removeTask() {
  if (!draft.value || !isBiz(draft.value.key)) return
  try {
    await ElMessageBox.confirm(`删除业务任务「${draft.value.name}」及其探测结果？`, '确认', { type: 'warning' })
    await deleteProbeConfig(draft.value.key)
    ElMessage.success('已删除')
    await loadTasks()
    draft.value = tasks.value.length ? select0(tasks.value[0]) : null
    emit('changed')
  } catch { /* 用户取消 */ }
}
function select0(t: Task): Task { selKey.value = t.key; return JSON.parse(JSON.stringify(t)) as Task }

// 存量后端组任务解除绑定：生成新的 biz key，保存后即转为独立任务（原后端组配置需手动删除）。
async function unbind() {
  if (!draft.value) return
  try {
    await ElMessageBox.confirm('解除后将作为新的独立业务任务保存；原后端组配置仍保留，可到资源树下钻处删除。继续？', '确认', { type: 'warning' })
    draft.value.key = 'biz:' + Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
    ElMessage.success('已转为独立任务，请点击「保存配置」')
  } catch { /* 用户取消 */ }
}

function save() {
  if (!draft.value || !canSave.value) return
  const d = draft.value
  emit('save', {
    key: d.key, name: d.name.trim(), project: d.project, elb: d.elb,
    targetType: d.targetType, target: d.target.trim(), uriPrefix: d.uriPrefix.trim(),
    tagKey: d.targetType === 'ecs_tag' ? d.tagKey : '',
    tagValue: d.targetType === 'ecs_tag' ? d.tagValue : '',
    asGroupID: d.targetType === 'as_group' ? d.asGroupID : '',
    asGroupName: d.targetType === 'as_group'
      ? (catalog.value.groups.find(g => g.id === d.asGroupID)?.name || d.asGroupName) : '',
    targetPort: (d.targetType === 'ecs_tag' || d.targetType === 'as_group') ? (d.targetPort || 80) : 0,
    configs: d.configs.filter(r => r.name.trim()).map(r => ({ ...r })),
  })
}
</script>

<style scoped>
.pc{display:inline-flex}
.pc-trigger{display:inline-flex;align-items:center;gap:6px;border:1px solid #d9ded7;background:#f7fbf8;color:#1d7a52;border-radius:7px;padding:6px 11px;font-size:12px;cursor:pointer;white-space:nowrap;transition:all .15s}
.pc-trigger:hover{background:#eaf7f0;border-color:#a8dfc4}
.pc-count{background:#d6f0e1;color:#1d7a52;border-radius:9px;padding:0 6px;font-size:11px;font-variant-numeric:tabular-nums}
.pc-mask{position:fixed;inset:0;background:rgba(18,24,33,.45);z-index:3000;display:flex;align-items:center;justify-content:center;padding:24px}
.pc-dialog{width:1000px;max-width:100%;max-height:92vh;background:#fff;border-radius:14px;box-shadow:0 20px 60px rgba(0,0,0,.22);display:flex;flex-direction:column;overflow:hidden;font-size:12px;color:#1f2329}
.pc-head{display:flex;justify-content:space-between;align-items:flex-start;padding:16px 20px;border-bottom:1px solid #e8ebf0;background:linear-gradient(180deg,#fcfdff,#fff)}
.pc-h1{font-size:16px;font-weight:600}
.pc-h2{font-size:11px;color:#8a919e;margin-top:4px}
.pc-x{border:0;background:none;font-size:22px;line-height:1;color:#a5acb8;cursor:pointer}
.pc-x:hover{color:#e5484d}
.pc-body{display:flex;min-height:460px;overflow:hidden}
.pc-side{width:280px;flex:none;border-right:1px solid #e8ebf0;background:#fafbfc;overflow-y:auto;max-height:64vh}
.pc-side-t{padding:12px 14px 8px;color:#7a8190;font-weight:600}
.pc-side-t span{color:#b6bcc8;font-weight:400}
.pc-new{display:block;width:calc(100% - 20px);margin:0 10px 8px;border:1px dashed #8fd0ac;background:#f7fbf8;color:#1d7a52;border-radius:7px;padding:8px;font-size:12px;font-weight:600;cursor:pointer}
.pc-new:hover{background:#eaf7f0;border-color:#1d7a52}
.pc-l{display:block;width:100%;text-align:left;border:0;border-bottom:1px solid #f0f2f5;background:#fff;padding:9px 14px;cursor:pointer;position:relative}
.pc-l:hover{background:#f4f8ff}
.pc-l.on{background:#eaf1ff;box-shadow:inset 3px 0 0 #2f6fed}
.pc-ln{display:block;font-weight:600;font-size:12px;color:#1f2329;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;padding-right:64px}
.pc-lp{display:block;color:#9aa1ad;font-size:10px;margin-top:3px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;padding-right:40px}
.pc-la{position:absolute;right:12px;top:10px;color:#2f6fed;font-size:10px}
.pc-tag-biz{position:absolute;right:12px;top:28px;color:#1d7a52;background:#e6f6ed;border-radius:4px;padding:0 5px;font-size:9px}
.pc-side-t2{border-top:1px solid #eef0f4;margin-top:6px;padding-top:12px}
.pc-side-hint{font-size:10px;color:#9aa1ad;line-height:15px;padding:0 14px 10px}
.pc-main{flex:1;min-width:0;padding:16px 18px;overflow-y:auto;max-height:64vh}
.pc-step{display:flex;gap:10px;margin-bottom:16px}
.pc-step-n{flex:none;width:22px;height:22px;border-radius:50%;background:#2f6fed;color:#fff;font-size:12px;font-weight:700;display:flex;align-items:center;justify-content:center;margin-top:1px}
.pc-step-body{flex:1;min-width:0}
.pc-step-t{font-weight:600;margin-bottom:8px;color:#1f2329}
.pc-step-sub{font-weight:400;color:#9aa1ad;font-size:11px;margin-left:6px}
.pc-name{flex:1;border:1px solid #d9dee7;border-radius:6px;padding:7px 10px;font-size:12px;outline:none;min-width:220px}
.pc-name:focus{border-color:#8fb0f0;box-shadow:0 0 0 3px rgba(47,111,237,.08)}
.pc-hint-inline{color:#9aa1ad;font-size:11px}
.pc-types{display:grid;grid-template-columns:repeat(4,1fr);gap:8px}
.pc-type-card{border:1px solid #e2e6ed;background:#fff;border-radius:8px;padding:10px 8px;text-align:left;cursor:pointer;transition:all .15s}
.pc-type-card:hover{border-color:#9dc0ff;background:#f7faff}
.pc-type-card.on{border-color:#2f6fed;background:#eaf1ff;box-shadow:0 0 0 2px rgba(47,111,237,.1)}
.pc-type-card b{display:block;font-size:12px;color:#1f2329;margin-bottom:3px}
.pc-type-card.on b{color:#2f6fed}
.pc-type-card span{display:block;font-size:10px;color:#9aa1ad}
.pc-res{background:#f7f9fc;border:1px solid #e8ebf0;border-radius:8px;padding:12px}
.pc-res-row{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.pc-res-row label{font-weight:600;white-space:nowrap}
.pc-input{flex:1;min-width:200px;border:1px solid #d9dee7;border-radius:6px;padding:6px 9px;font-family:ui-monospace,Consolas,monospace;font-size:12px;outline:none;background:#fff}
.pc-input:focus{border-color:#8fb0f0;box-shadow:0 0 0 3px rgba(47,111,237,.08)}
.pc-res-hint{color:#9aa1ad;font-size:11px;margin-top:7px}
.pc-dyn{background:#f2f8ff;border:1px solid #cfe0fb;border-radius:8px;padding:12px}
.pc-dyn-t{font-weight:600;color:#2f6fed;margin-bottom:9px}
.pc-dyn-t span{font-weight:400;color:#7a8190;font-size:11px;margin-left:6px}
.pc-dyn-row{display:flex;align-items:center;gap:8px;margin-bottom:8px;flex-wrap:wrap}
.pc-dyn-row label{font-weight:600;white-space:nowrap;font-size:11px}
.pc-type{border:1px solid #d9dee7;border-radius:6px;padding:6px 9px;font-size:12px;background:#fff;outline:none}
.pc-dyn .pc-type{padding:5px 8px;font-size:11px}
.pc-dyn .pc-group{flex:1;min-width:220px}
.pc-group-q{flex:1;min-width:200px;border:1px solid #d9dee7;border-radius:6px;padding:5px 8px;font-size:11px;outline:none}
.pc-group-q:focus{border-color:#8fb0f0;box-shadow:0 0 0 3px rgba(47,111,237,.08)}
.pc-dyn .pc-group[size]{height:auto;padding:2px 4px}
.pc-port{width:80px;border:1px solid #d9dee7;border-radius:6px;padding:5px 8px;font-size:11px;outline:none}
.pc-dyn-match{color:#4a5568;font-size:11px;background:#fff;border:1px dashed #cfe0fb;border-radius:6px;padding:6px 9px}
.pc-dyn-match b{color:#2f6fed;font-size:13px}
.pc-dyn-err{color:#c62a2f}
.pc-iam{margin-top:8px;font-size:10px;color:#7a8190;line-height:16px}
.pc-iam code{display:block;background:#fff;border:1px solid #e8ebf0;border-radius:5px;padding:4px 7px;color:#c62a2f;font-family:ui-monospace,Consolas,monospace;margin-top:3px}
.pc-src{display:flex;gap:6px;margin-top:10px}
.pc-src-tab{border:1px solid #d9ded7;background:#fff;color:#6b7280;border-radius:6px;padding:5px 10px;font-size:11px;cursor:pointer}
.pc-src-tab.on{background:#eaf1ff;border-color:#9dc0ff;color:#2f6fed;font-weight:600}
.pc-host-q{width:100%;box-sizing:border-box;border:1px solid #d9ded7;border-radius:6px;padding:6px 9px;font-size:11px;margin-bottom:8px}
.pc-members{background:#f7fbf8;border:1px solid #dceee3;border-radius:8px;padding:10px 12px;margin-top:8px}
.pc-members-t{font-weight:600;color:#1d7a52;margin-bottom:7px}
.pc-members-list{display:flex;flex-wrap:wrap;gap:6px;max-height:90px;overflow-y:auto}
.pc-member{display:flex;flex-direction:column;align-items:flex-start;border:1px solid #cfe6d8;background:#fff;color:#1f2329;border-radius:6px;padding:5px 8px;cursor:pointer;font-size:11px;line-height:15px}
.pc-member:hover{background:#eaf7f0;border-color:#8fd0ac}
.pc-member span{color:#7a8190;font-size:10px;font-family:ui-monospace,Consolas,monospace}
.pc-members-empty{color:#9aa1ad;font-size:11px}
.pc-table-wrap{border:1px solid #e8ebf0;border-radius:8px;overflow:hidden;margin-top:4px}
.pc-table-wrap table{width:100%;border-collapse:collapse}
.pc-table-wrap th{background:#f7f9fc;color:#7a8190;font-weight:500;text-align:left;padding:8px 9px;border-bottom:1px solid #e8ebf0;white-space:nowrap}
.pc-table-wrap td{padding:6px 8px;border-bottom:1px solid #f1f3f6}
.pc-table-wrap input,.pc-table-wrap select{width:100%;box-sizing:border-box;border:1px solid #e2e6ed;border-radius:5px;padding:5px 7px;font-size:11px;outline:none;background:#fff;color:#1f2329}
.pc-table-wrap input:focus,.pc-table-wrap select:focus{border-color:#8fb0f0}
.pc-table-wrap input[type=number]{width:72px}
.pc-check{text-align:center}
.pc-check input{width:auto}
.pc-del{border:0;background:#fff;color:#b6bcc8;cursor:pointer;font-size:13px}
.pc-del:hover{color:#e5484d}
.pc-add{border:1px dashed #b7c9ee;background:#f7faff;color:#2f6fed;border-radius:6px;padding:7px 12px;font-size:12px;cursor:pointer;margin:10px}
.pc-add:hover{background:#eaf1ff}
.pc-uri-hint{margin-top:8px;background:#f7f9fc;border:1px solid #e8ebf0;border-radius:6px;padding:8px 10px;color:#7a8190;font-size:11px;line-height:18px}
.pc-uri-hint b{color:#2f6fed;font-weight:600}
.pc-uri-hint code{font-family:ui-monospace,Consolas,monospace;background:#fff;border:1px solid #e2e6ed;border-radius:4px;padding:1px 5px;color:#c2410c;font-size:11px}
.pc-preview{margin-top:14px;background:#fbfcfe;border:1px dashed #d9dee7;border-radius:8px;padding:10px 12px}
.pc-preview-t{font-weight:600;color:#646a76;margin-bottom:7px}
.pc-preview-row{display:flex;align-items:center;gap:8px;padding:3px 0;flex-wrap:wrap}
.pc-preview-row code{font-family:ui-monospace,Consolas,monospace;font-size:11px;color:#2f6fed}
.pc-preview-meta{color:#9aa1ad;font-size:10px}
.pc-method{font-size:9px;font-weight:700;padding:1px 5px;border-radius:3px;background:#eaf7f0;color:#1d7a52}
.pc-method.post{background:#fff3e2;color:#c47a12}
.pc-method.delete{background:#fdecec;color:#c62a2f}
.pc-preview-empty{color:#b6bcc8}
.pc-placeholder{display:flex;align-items:center;justify-content:center;height:100%;color:#b6bcc8}
.pc-foot{display:flex;align-items:center;gap:10px;padding:12px 20px;border-top:1px solid #e8ebf0;background:#fafbfc}
.pc-foot-tip{flex:1;color:#9aa1ad;font-size:11px}
.pc-cancel,.pc-save,.pc-unbind,.pc-del-task{border-radius:6px;padding:7px 16px;font-size:12px;cursor:pointer;white-space:nowrap}
.pc-cancel{border:1px solid #d9dee7;background:#fff;color:#565b66}
.pc-save{border:1px solid #2f6fed;background:#2f6fed;color:#fff;font-weight:600}
.pc-save:hover{background:#1f5fd8}
.pc-save:disabled{background:#b8cdf0;border-color:#b8cdf0;cursor:not-allowed}
.pc-unbind{border:1px solid #e0a026;background:#fff9ec;color:#a8760a}
.pc-del-task{border:1px solid #f2b3ab;background:#fff5f4;color:#c62a2f}
</style>
