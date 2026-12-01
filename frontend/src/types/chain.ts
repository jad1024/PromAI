// 业务透视链路视图的通用数据契约（数据源：华为云 CES / ELB / ECS 只读 API）。

export type ChainStatus = 'ok' | 'warn' | 'crit'
export type ChainRole = 'api' | 'netty' | 'base' | 'admin'

export interface ChainKpi {
  k: string
  v: string | number
  s?: string
  chip?: string
  cls: string
}

export interface ChainListener {
  key: string
  name: string
  sub: string
  // 每个监听器独立的入网 / 出网速率（Byte/s，来自 CES lbaas_* 双维度）。
  inBps?: number
  outBps?: number
  // 所属 ELB ID，用于和后端成员、流量对账。
  elbId?: string
  // 该监听器后端组里真实绑定的主机 ID（来自 ELB pools/{id}/members 的 instance_id）。
  memberIds?: string[]
  // 后端组名称，展示在「监听器 ↔ 主机」对应关系中。
  poolName?: string
  // 协议标签（已做中文可读化，如「HTTPS · 证书卸载到 ELB」）。
  protocol?: string
  trafficIn?: string
  trafficOut?: string
  // 附加负载摘要，例如「QPS 12,400 · 长连接 48,952」，与出入网并列展示。
  traffic?: string
  status: ChainStatus
  chip: string
  link: string
  role: ChainRole
  // AS 不再是链路层级的组成部分；仅保留字段兼容，展示层已移除。
  asKey: string
  asName: string
  cur: number
  min: number
  max: number
  suggest: boolean
  real: boolean
}

export interface ChainHost {
  key: string
  name: string
  role: ChainRole
  as: string
  cpu: number
  mem: number
  status: ChainStatus
  // 后端成员信息：私有 IP / 端口 / 所属后端组，用来突出「监听器 ↔ 主机」一一对应。
  address?: string
  port?: number
  poolName?: string
  listenerKey?: string
}

// 单个流量时序点（来自 CES，单位 Byte/s）。
export interface TrafficPoint {
  t: number
  v: number
}

// 单张 ELB 的内外网实时流量与昨日同期环比（Byte/s、%）。
export interface ChainELBMetric {
  id: string
  name: string
  eip?: string
  inBps: number
  outBps: number
  publicInBps: number
  publicOutBps: number
  privateInBps: number
  privateOutBps: number
  bandwidthMbps: number
  inMbps: number
  outMbps: number
  inUsagePct: number
  outUsagePct: number
  publicInUsage: number
  publicOutUsage: number
  inChange: number | null
  outChange: number | null
  publicInChange: number | null
  publicOutChange: number | null
  privateInChange: number | null
  privateOutChange: number | null
  publicAvailable: boolean
}

// 真实流量指标（华为云 CES）。无资源/无权限时 hasData=false，前端显示「暂无监控数据」。
export interface ChainTraffic {
  hasData: boolean
  reason?: string
  region?: string
  from?: number
  to?: number
  // 公网入口 EIP 地址与带宽规格（来自 ELB 绑定的公网 IP）。
  eip?: string
  bandwidth?: string
  elbCount: number
  hostCount: number
  inSeries: TrafficPoint[]
  outSeries: TrafficPoint[]
  inCurrent: number
  outCurrent: number
  concurrency: number
  qps: number
  elbs: ChainELBMetric[]
}

export interface ChainViewData {
  kpis: ChainKpi[]
  listeners: ChainListener[]
  hosts: ChainHost[]
  // 流量展示控制：real=真实 CES 数据，empty=明确标注无数据。
  trafficMode?: 'real' | 'empty'
  traffic?: ChainTraffic
  // 公网入口 IP / 带宽，以及 ELB 左右两侧（入向 / 出向）的流量标注。
  // 公网入口与流量标注由 CES / ELB 真实指标派生。
  eip?: string
  bandwidth?: string
  flowIn?: string
  flowOut?: string
}
