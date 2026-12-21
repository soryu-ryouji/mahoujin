import { fetchArtifact, request } from './client'
import type {
  ClientInfo,
  ClusterNode,
  Deployment,
  Job,
  JobStatus,
  ListResponse,
  NodeDiscoveryResponse,
  NodeMonitorResponse,
  PipelineCatalogEntry,
  Summary,
} from '../types'

export const healthApi = {
  check: () => request<{ status?: string }>('/health', { auth: false }),
}

export const summaryApi = {
  get: () => request<Summary>('/summary'),
}

export const clientsApi = {
  deploy: (source: string, target: string, bundles: string[]) =>
    request<Deployment>('/deployments', { method: 'POST', body: JSON.stringify({ source, target, bundles }) }),
  cancelDeployment: (id: string) =>
    request<Deployment>(`/deployments/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
  async list(): Promise<ClientInfo[]> {
    const response = await request<ListResponse<ClientInfo>>('/clients')
    return response.items
  },
}

export const nodesApi = {
  async list(): Promise<ClusterNode[]> {
    const response = await request<ListResponse<ClusterNode>>('/nodes')
    return response.items
  },
  check: (id: string) =>
    request<ClusterNode>(`/nodes/${encodeURIComponent(id)}/check`, { method: 'POST' }),
  discover: (id: string) =>
    request<NodeDiscoveryResponse>(`/nodes/${encodeURIComponent(id)}/discover`, { method: 'POST' }),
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
  async list(status?: JobStatus, limit = 100): Promise<Job[]> {
    const query = new URLSearchParams({ limit: String(limit) })
    if (status) query.set('status', status)
    const response = await request<ListResponse<Job>>(`/jobs?${query.toString()}`)
    return response.items
  },
  get: (id: string) => request<Job>(`/jobs/${encodeURIComponent(id)}`),
  cancel: (id: string) => request<Job>(`/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
}

export { fetchArtifact }
