import { fetchArtifact, request } from './client'
import type {
  CleanupResult,
  ClientInfo,
  ClusterNode,
  Deployment,
  Job,
  JobStatus,
  ListResponse,
  NodeMonitorResponse,
  PipelineCatalogEntry,
  ServerCatalog,
  Summary,
} from '../types'

export const healthApi = {
  check: () => request<{ status?: string }>('/health', { auth: false }),
}

export const summaryApi = {
  get: () => request<Summary>('/summary'),
}

export const clientsApi = {
  cache: (bundles: string[]) => request<ServerCatalog>('/catalog/cache', { method: 'POST', body: JSON.stringify({ bundles }) }),
  deploy: (target: string, bundles: string[], replace = false) =>
    request<Deployment>('/deployments', { method: 'POST', body: JSON.stringify({ target, bundles, replace }) }),
  cancelDeployment: (id: string) =>
    request<Deployment>(`/deployments/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  list: () => request<ListResponse<ClientInfo> & { catalog?: ServerCatalog }>('/clients'),
  remove: (id: string) => request<void>(`/clients/${encodeURIComponent(id)}`, { method: 'DELETE' }),
}

export const nodesApi = {
  async list(): Promise<ClusterNode[]> {
    const response = await request<ListResponse<ClusterNode>>('/nodes')
    return response.items
  },
  check: (id: string) =>
    request<ClusterNode>(`/nodes/${encodeURIComponent(id)}/check`, { method: 'POST' }),
  monitor: (id: string) =>
    request<NodeMonitorResponse>(`/nodes/${encodeURIComponent(id)}/monitor`),
}

export const hostsApi = {
  async unblock(hostId: string): Promise<ClusterNode[]> {
    const response = await request<ListResponse<ClusterNode>>(`/hosts/${encodeURIComponent(hostId)}/unblock`, {
      method: 'POST',
    })
    return response.items
  },
}

export const pipelinesApi = {
  async catalog(): Promise<PipelineCatalogEntry[]> {
    const response = await request<ListResponse<PipelineCatalogEntry>>('/pipelines')
    return response.items
  },
}

export const jobsApi = {
  releaseSlot: (id: string) => request<void>('/jobs/' + encodeURIComponent(id) + '/release-slot', {
    method: 'POST', body: JSON.stringify({ confirmed: true }),
  }),
  async list(status?: JobStatus, limit = 100, mine = false): Promise<Job[]> {
    const query = new URLSearchParams({ limit: String(limit) })
    if (status) query.set('status', status)
    if (mine) query.set('mine', 'true')
    const response = await request<ListResponse<Job>>(`/jobs?${query.toString()}`)
    return response.items
  },
  get: (id: string) => request<Job>(`/jobs/${encodeURIComponent(id)}`),
  cancel: (id: string) => request<Job>(`/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  remove: (id: string) => request<void>(`/jobs/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  removeMany: (ids: string[]) => request<CleanupResult>('/jobs/batch-delete', {
    method: 'POST', body: JSON.stringify({ ids }),
  }),
  removeArtifacts: (ids: string[]) => request<CleanupResult>('/artifacts/batch-delete', {
    method: 'POST', body: JSON.stringify({ ids }),
  }),
  prune: (olderThanDays: number) => request<CleanupResult>('/jobs/prune', {
    method: 'POST', body: JSON.stringify({ olderThanDays }),
  }),
}

export { fetchArtifact }
