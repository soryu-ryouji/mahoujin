import type { ClusterNode, PipelineCatalogEntry } from '../types'

export function resourceAvailable(resource: Pick<ClusterNode, 'enabled' | 'blocked' | 'health'>) {
  return resource.enabled && !resource.blocked && resource.health === 'online'
}

const statusLabels = {
  client_offline: '客户端离线', offline: '资源离线', disabled: '资源停用',
  blocked: '主机锁定', unknown: '待检查', busy: '忙碌', online: '在线',
}

export function pipelineStatus(entry?: PipelineCatalogEntry) {
  if (!entry?.resources) return { status: 'unknown', label: '状态未知', detail: '', name: '' } as const
  const { resources, onlineResources } = entry
  const idle = resources.find(r => r.status === 'online')
  const first = idle ?? resources.find(r => r.status === 'busy') ?? resources[0]
  const status = idle ? 'online' : onlineResources ? 'busy' : 'disabled'
  let label = '无匹配资源'
  if (idle) label = `${onlineResources}/${resources.length} 在线`
  else if (onlineResources) label = '忙碌 · 可排队'
  else if (first) label = resources.every(r => r.status === first.status) ? statusLabels[first.status] : '暂无可用资源'
  const detail = resources.map(r => `${r.clientId} / ${r.name} · ${statusLabels[r.status]}`).join('\n')
  const name = first ? `${first.clientId} / ${first.name}` : ''
  return { status, label, detail, name } as const
}
