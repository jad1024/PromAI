// 业务透视「灭火图」下钻树的数据契约。
// 顶层是项目节点画布（无 BU 层），点击逐层下钻：项目 → ELB → 监听器，
// 下钻到监听器时直接展示三栏链路视图（数据来自华为云只读 API）。
import type { ChainViewData } from './chain'

export type FiremapLevel = 'bu' | 'project' | 'elb' | 'listener' | 'pool' | 'host'
export type FiremapStatus = 'ok' | 'warn' | 'crit'

// 业务 API 拨测结果（主动探测，不依赖告警触发）。
export type ProbeStatus = 'ok' | 'fail' | 'timeout'
export type ProbeTargetType = 'domain' | 'internal' | 'ecs_tag' | 'as_group'

export interface ApiProbe {
  key: string          // 唯一标识
  name: string         // API 名称，如「行情快照查询」
  method: string       // GET / POST
  path: string         // 完整请求路径（= uriPrefix + relPath）
  status: ProbeStatus  // 探测结果
  code: number         // HTTP 状态码（timeout 时为 0）
  latency: number      // 耗时 ms
  rate: number         // 近 5 分钟成功率 0-100
  checkedAt: string    // 最近探测时间 HH:mm:ss
  target?: string      // 探测目标（后端服务器组 / 单台主机 / 公网域名）
  targetType?: ProbeTargetType
  targetHost?: string  // 动态目标本轮实际探测的机器（IP:端口 · 主机名）
}

// 一个后端服务器组下的 API 探测配置：同一后端组共享 target + uriPrefix，API 只填相对路径。
export interface ApiProbeConfig {
  name: string
  method: string
  relPath: string      // 相对 URI，如 /snapshot
  expect: number       // 期望 HTTP 状态码
  timeout: number      // 超时 ms
  enabled: boolean
}

// 后端服务器组里的单台成员，供「内网单机」探测目标选择。
export interface ProbeMember {
  id: string
  name: string
  address: string
  port: number
}

// 单条故障项：逐层上透时保留「哪一层 / 哪个资源 / 什么指标超阈值」。
// 例：{ level: 'host', name: 'ecs-quote-03', metric: 'CPU 92%', status: 'crit' }
export interface FaultItem {
  level: FiremapLevel
  name: string
  metric: string
  status: FiremapStatus
}

export interface FiremapNode {
  key: string
  name: string
  level: FiremapLevel
  status: FiremapStatus
  size: number                 // 相对规模，决定椭圆大小
  sub?: string                 // 椭圆内副标题 / 关键指标
  hosts?: number               // 主机数量，节点卡片展示
  elbs?: number                // ELB 数量，节点卡片展示
  uriPrefix?: string           // 后端组下 API 的共享 URI 前缀
  probeTarget?: string         // 静态探测目标基础 URL（如 https://quote.example.com）
  probeTargetType?: ProbeTargetType // domain / internal / ecs_tag / as_group
  probeTagKey?: string         // ecs_tag 目标：标签键
  probeTagValue?: string       // ecs_tag 目标：标签值
  probeASGroupID?: string      // as_group 目标：伸缩组 ID
  probeASGroupName?: string    // as_group 目标：伸缩组名称
  probeTargetPort?: number     // 动态目标业务端口
  apiConfig?: ApiProbeConfig[] // 可编辑的拨测配置
  api?: ApiProbe[]             // 该节点的业务 API 拨测结果
  project?: string             // 所属企业项目（项目层下钻后保留，用于拨测配置元数据）
  members?: ProbeMember[]      // 后端组成员，pool 节点用于内网单机目标选择
  // ELB 实时内外网流量与昨日同期环比（Byte/s、%）。
  inBps?: number
  outBps?: number
  publicInBps?: number
  publicOutBps?: number
  privateInBps?: number
  privateOutBps?: number
  // 带宽口径（Mbit/s）与使用率（%），-1=无带宽规格。
  bandwidthMbps?: number
  inMbps?: number
  outMbps?: number
  inUsagePct?: number
  outUsagePct?: number
  publicInUsage?: number
  publicOutUsage?: number
  inChange?: number | null
  outChange?: number | null
  publicAvailable?: boolean
  // CES 指标按阈值判定的状态，与 API 拨测状态合并后写入 status，实现逐层上透。
  metricStatus?: FiremapStatus
  // 本节点自身故障项（主机 CPU/内存、监听器流量、API 失败等）。
  faults?: FaultItem[]
  // 自身 + 所有子孙的故障项聚合结果，供卡片/列表展示「故障项」明细。
  allFaults?: FaultItem[]
  children?: FiremapNode[]     // 下一层节点
  chain?: ChainViewData        // 末端链路视图数据（无 children 时展示）
}
