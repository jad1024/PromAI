// 业务透视异常阈值：应用内配置，保存在浏览器本地，仅用于页面状态着色与逐层上透。
// 不调用华为云告警规则 API、不修改任何云资源（当前 IAM 策略为纯只读）。
import type { FiremapStatus } from '../types/firemap'

export interface AlertThresholds {
  inWarn: number // 单监听器入网 MB/s 告警
  inCrit: number
  outWarn: number // 单监听器出网 MB/s 告警
  outCrit: number
  changeWarn: number // ELB 内外网流量与所选基准环比告警（%，绝对值）
  changeCrit: number
  usageWarn: number // ELB 带宽使用率高负载（%）
  usageCrit: number // ELB 带宽使用率严重（%）
  defaultBandwidthMbps: number // 云 API 未上报带宽规格时的估算基准（Mbit/s）
  connWarn: number // 项目级并发连接告警
  connCrit: number
  cpuWarn: number // 主机 CPU % 告警
  cpuCrit: number
  memWarn: number // 主机内存 % 告警
  memCrit: number
}

// 默认阈值高于当前实测正常水位（单监听器出网峰值约 36 MB/s），避免误报。
export const DEFAULT_THRESHOLDS: AlertThresholds = {
  inWarn: 20, inCrit: 50,
  outWarn: 100, outCrit: 200,
  // 环比默认按 ±50% 高负载、±100% 异常；突增/突降都告警（按绝对值判定）。
  changeWarn: 50, changeCrit: 100,
  // 带宽使用率：80% 高负载、95% 严重；无带宽规格（值为 -1）不参与判定。
  usageWarn: 80, usageCrit: 95,
  // 华为云共享型 ELB 的 API 常不返回带宽规格，默认按 1000 Mbit/s 估算使用率，可在阈值弹窗调整。
  defaultBandwidthMbps: 1000,
  // 项目级并发实测峰值约 12 万，默认阈值需高于正常水位，否则所有 ELB 都会误报。
  connWarn: 200000, connCrit: 400000,
  cpuWarn: 70, cpuCrit: 90,
  memWarn: 80, memCrit: 95,
}

const KEY = 'promai_bt_thresholds'
export const MB = 1024 * 1024

export function loadThresholds(): AlertThresholds {
  try {
    const raw = localStorage.getItem(KEY)
    if (!raw) return { ...DEFAULT_THRESHOLDS }
    return { ...DEFAULT_THRESHOLDS, ...JSON.parse(raw) }
  } catch {
    return { ...DEFAULT_THRESHOLDS }
  }
}

export function saveThresholds(t: AlertThresholds): void {
  localStorage.setItem(KEY, JSON.stringify(t))
}

// 数值超阈值判定：>= crit 为严重，>= warn 为高负载。
export function statusByValue(v: number | undefined, warn: number, crit: number): FiremapStatus {
  if (v === undefined || !Number.isFinite(v) || v < 0) return 'ok'
  if (v >= crit) return 'crit'
  if (v >= warn) return 'warn'
  return 'ok'
}

// 环比变化判定：突增与突降都按绝对值比较，返回 critical / warning / ok。
// null（基准为 0 不可比）与 undefined / NaN 一样视为「无环比」，不告警。
export function statusByChange(value: number | null | undefined, warn: number, crit: number): FiremapStatus {
  if (value === undefined || value === null || !Number.isFinite(value)) return 'ok'
  const abs = Math.abs(value)
  if (abs >= crit) return 'crit'
  if (abs >= warn) return 'warn'
  return 'ok'
}

// 计算最终展示的使用率：后端有真实带宽规格（reported>=0）直接用；
// 否则（-1，华为云共享型 ELB 常不返回规格）按可配置基准估算，让人能看出水位。
// 返回 -1 表示彻底无法估算（无带宽值或基准<=0）。
export function effectiveUsagePct(reported: number | undefined, mbps: number | undefined, fallbackMbps: number): number {
  if (reported !== undefined && Number.isFinite(reported) && reported >= 0) return reported
  if (mbps === undefined || !Number.isFinite(mbps) || mbps < 0) return -1
  if (!fallbackMbps || fallbackMbps <= 0) return -1
  return mbps * 100 / fallbackMbps
}

// 带宽使用率判定：-1（无规格）/非数值不参与，>=crit 严重，>=warn 高负载。
export function statusByUsage(value: number | undefined, warn: number, crit: number): FiremapStatus {
  if (value === undefined || !Number.isFinite(value) || value < 0) return 'ok'
  if (value >= crit) return 'crit'
  if (value >= warn) return 'warn'
  return 'ok'
}

// 逐层上透：任一子节点异常，父节点取最严重状态。
export function worstStatus(...ss: Array<FiremapStatus | undefined>): FiremapStatus {
  if (ss.includes('crit')) return 'crit'
  if (ss.includes('warn')) return 'warn'
  return 'ok'
}
