// 把后端服务器组上的拨测配置转换成探测结果：同一后端组共享 uriPrefix，API 只填相对路径。
// 已存在的 API 保留上一次探测状态，新增 API 默认成功（真实探测由后端接口覆盖）。
import type { ApiProbe, ApiProbeConfig, FiremapNode, ProbeTargetType } from '../types/firemap'

export function buildProbes(node: FiremapNode, uriPrefix: string, configs: ApiProbeConfig[], targetType: ProbeTargetType = 'domain'): ApiProbe[] {
  const prefix = (uriPrefix || '').trim()
  const now = new Date().toTimeString().slice(0, 8)
  const old = node.api || []
  return configs.filter(c => c.enabled).map((c, i) => {
    const rel = (c.relPath || '').trim()
    const path = prefix + (rel.startsWith('/') || !rel ? rel : '/' + rel)
    const prev = old.find(p => p.name === c.name && p.path === path)
    return {
      key: node.key + '-api-' + i,
      name: c.name || '未命名 API',
      method: c.method || 'GET',
      path,
      status: prev?.status || 'ok',
      code: prev?.code ?? (c.expect || 200),
      latency: prev?.latency ?? (40 + (i % 5) * 17),
      rate: prev?.rate ?? 100,
      checkedAt: prev?.checkedAt || now,
      target: node.name,
      targetType,
    }
  })
}

// 按后端服务器组配置后，重新计算该节点状态：任一 API 失败=crit，超时=warn，全成功=ok。
export function statusFromProbes(probes: ApiProbe[]): 'ok' | 'warn' | 'crit' {
  if (probes.some(p => p.status === 'fail')) return 'crit'
  if (probes.some(p => p.status === 'timeout')) return 'warn'
  return 'ok'
}

// 展示用：把每一层的子孙 API 聚合到该层节点上，让项目/ELB 画布也能看到并筛选
// 下钻后的全部探测；children 保持原样，保证下钻与配置仍用原始树。
export function withAggregatedApi(nodes: FiremapNode[]): FiremapNode[] {
  return nodes.map(n => {
    const childApi = (n.children || []).flatMap(c => withAggregatedApi([c])[0].api || [])
    const api = [...(n.api || []), ...childApi]
    return { ...n, api: api.length ? api : undefined }
  })
}

// 从树上收集全部后端服务器组节点（带 ELB/监听器路径，便于配置弹窗选择）。
export function collectPools(nodes: FiremapNode[], trail: string[] = []): Array<{ node: FiremapNode; path: string }> {
  const out: Array<{ node: FiremapNode; path: string }> = []
  for (const n of nodes) {
    const next = trail.concat(n.name)
    if (n.level === 'pool') out.push({ node: n, path: next.join(' › ') })
    if (n.children?.length) out.push(...collectPools(n.children, next))
  }
  return out
}
