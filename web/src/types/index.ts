export type Provider = 'comfyui' | 'yue2'
export type PipelineKind = 'image' | 'audio'
export type NodeHealth = 'unknown' | 'online' | 'offline'
export type JobStatus = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled'

export interface ClusterNode {
  id: string
  name: string
  provider: Provider
  baseUrl: string
  hostId: string
  pipelines: string[]
  enabled: boolean
  blocked: boolean
  health: NodeHealth
  statusMessage: string
  lastCheckedAt: string | null
  lastAssignedAt: string | null
  createdAt: string
  updatedAt: string
}

export type NodeInput = Pick<
  ClusterNode,
  'name' | 'provider' | 'baseUrl' | 'hostId' | 'pipelines' | 'enabled'
>

export interface DiscoveredModel {
  kind: string
  names: string[]
  nodeTypes: string[]
  inputNames: string[]
}

export interface DiscoveredWorkflow {
  name: string
  path: string
  format: 'api' | 'ui' | 'unknown'
  executable: boolean
  pipeline?: string
  importStatus: 'pending' | 'imported' | 'updated' | 'existing' | 'conflict' | 'unsupported'
  message?: string
}

export interface NodeSystemInfo {
  os: string
  ramTotal: number
  ramFree: number
  comfyuiVersion: string
  pythonVersion: string
  pytorchVersion: string
  embeddedPython: boolean
}

export interface NodeDeviceInfo {
  name: string
  type: string
  index: number
  vramTotal: number
  vramFree: number
  torchVramTotal: number
  torchVramFree: number
  gpuUtilization: number | null
}

export interface NodeSystemStats {
  system: NodeSystemInfo
  devices: NodeDeviceInfo[]
  collectedAt: string
}

export interface GPUMetrics {
  index: number
  name: string
  utilization: number | null
  memoryTotal: number
  memoryUsed: number
  memoryFree: number
  temperature: number | null
}

export interface HostMonitor {
  clientId: string
  hostId: string
  receivedAt: string
  stale: boolean
  gpus: GPUMetrics[]
}

export interface NodeDiscoveryResponse {
  node: ClusterNode
  system: NodeSystemStats | null
  models: DiscoveredModel[]
  workflows: DiscoveredWorkflow[]
  warnings: string[]
  monitor: HostMonitor | null
  imported: number
  updated: number
  existing: number
}

export interface NodeMonitorResponse {
  monitor: HostMonitor | null
}

export interface Pipeline {
  name: string
  kind: PipelineKind
  provider: Provider
  description: string
  config: Record<string, unknown>
  createdAt: string
  updatedAt: string
}

export interface PipelineInput {
  name: string
  kind: PipelineKind
  provider: Provider
  description: string
  config: Record<string, unknown>
}

export type PipelineUpdate = Omit<PipelineInput, 'name'>

export interface Artifact {
  id: string
  jobId: string
  name: string
  mediaType: string
  size: number
  url: string
  createdAt: string
}

export interface Job {
  id: string
  idempotencyKey: string
  pipeline: string
  kind: PipelineKind
  provider: Provider
  input: Record<string, unknown>
  status: JobStatus
  attempt: number
  maxAttempts: number
  nodeId: string | null
  hostId: string | null
  remoteJobId: string | null
  error: string | null
  createdAt: string
  updatedAt: string
  startedAt: string | null
  finishedAt: string | null
  artifacts: Artifact[]
}

export interface JobInput {
  pipeline: string
  input: Record<string, unknown>
  maxAttempts: number
}

export interface Summary {
  nodes: {
    total: number
    online: number
    offline: number
    busy: number
  }
  jobs: Record<JobStatus, number>
  hosts: {
    total: number
    busy: number
  }
}

export interface ListResponse<T> {
  items: T[]
}

export interface ApiErrorBody {
  error: {
    code: string
    message: string
  }
}
