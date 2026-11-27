import { fetchArtifact, request } from './client'
import type {
  ClusterNode,
  Job,
  JobInput,
  JobStatus,
  ListResponse,
  NodeInput,
  NodeDiscoveryResponse,
  NodeMonitorResponse,
  Pipeline,
  PipelineInput,
  PipelineUpdate,
  Summary,
} from '../types'

export const healthApi = {
  check: () => request<{ status?: string }>('/health', { auth: false }),
}

export const summaryApi = {
  get: () => request<Summary>('/summary'),
}

export const nodesApi = {
  async list(): Promise<ClusterNode[]> {
    const response = await request<ListResponse<ClusterNode>>('/nodes')
    return response.items
  },
  create: (input: NodeInput) =>
    request<ClusterNode>('/nodes', { method: 'POST', body: JSON.stringify(input) }),
  update: (id: string, input: NodeInput) =>
    request<ClusterNode>(`/nodes/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  remove: (id: string) =>
    request<void>(`/nodes/${encodeURIComponent(id)}`, { method: 'DELETE' }),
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
  async list(): Promise<Pipeline[]> {
    const response = await request<ListResponse<Pipeline>>('/pipelines')
    return response.items
  },
  create: (input: PipelineInput) =>
    request<Pipeline>('/pipelines', { method: 'POST', body: JSON.stringify(input) }),
  update: (name: string, input: PipelineUpdate) =>
    request<Pipeline>(`/pipelines/${encodeURIComponent(name)}`, {
      method: 'PUT',
      body: JSON.stringify(input),
    }),
  remove: (name: string) =>
    request<void>(`/pipelines/${encodeURIComponent(name)}`, { method: 'DELETE' }),
}

export const jobsApi = {
  async list(status?: JobStatus, limit = 100): Promise<Job[]> {
    const query = new URLSearchParams({ limit: String(limit) })
    if (status) query.set('status', status)
    const response = await request<ListResponse<Job>>(`/jobs?${query.toString()}`)
    return response.items
  },
  get: (id: string) => request<Job>(`/jobs/${encodeURIComponent(id)}`),
  create: (input: JobInput, idempotencyKey: string) =>
    request<Job>('/jobs', {
      method: 'POST',
      headers: { 'Idempotency-Key': idempotencyKey },
      body: JSON.stringify(input),
    }),
  cancel: (id: string) => request<Job>(`/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' }),
}

export { fetchArtifact }
