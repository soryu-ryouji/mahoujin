import type { ClientResourceStatus, ClusterNode, PipelineCatalogEntry } from '../types'
import { kindLabels, providerLabels } from './format'

// A resource's name, ID and provider are often just different casings of “ComfyUI”.
export function resourceDescription(resource: ClientResourceStatus | ClusterNode) {
  const provider = resource.capability.label || providerLabels[resource.provider] || resource.provider
  const id = 'resourceId' in resource ? resource.resourceId : resource.id
  const seen = new Set([resource.name.toLowerCase()])
  const parts: string[] = []
  for (const name of [provider, id]) {
    if (!name || seen.has(name.toLowerCase())) continue
    seen.add(name.toLowerCase())
    parts.push(name)
  }
  const kinds = resource.capability.kinds.map(kind => kindLabels[kind] ?? kind)
  if (kinds.length) parts.push(kinds.join(' / '))
  return parts.join(' · ')
}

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
