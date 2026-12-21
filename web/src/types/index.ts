export type Provider = string
export type PipelineKind = string

export interface ProviderInfo {
  id: Provider
  label: string
  target: 'host' | 'slots'
  kinds: PipelineKind[]
  discovery: boolean
  fileUpload: boolean
  example?: Record<string, unknown>
}

export interface PipelineContract {
  inputSchema?: Record<string, unknown>
  outputs?: { mediaType: string }[]
}

export type NodeHealth = 'unknown' | 'online' | 'offline'
export type JobStatus = 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled'

export interface ClusterNode {
  capacity: number
  inUse: number
  id: string
  name: string
  provider: Provider
  baseUrl: string
  capability: ProviderInfo
  hostId: string
  clientId: string
  resourceId: string
  workerUrl: string
  pipelines: string[]
  publicationConflicts?: string[]
  manualPipelines: string[]
  discoveredPipelines: string[]
  autoPipelines: boolean
  lastDiscoveryAttemptAt: string | null
  lastDiscoveredAt: string | null
  discoveryError: string
  enabled: boolean
  blocked: boolean
  health: NodeHealth
  statusMessage: string
  lastCheckedAt: string | null
  lastAssignedAt: string | null
  lastHeartbeatAt: string | null
  createdAt: string
  updatedAt: string
}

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

export interface SystemMetrics {
  cpuUtilization: number | null
  memoryTotal: number
  memoryUsed: number
}

export interface ClientMonitor {
  clientId: string
  hostId: string
  workerUrl: string
  receivedAt: string
  stale: boolean
  system: SystemMetrics | null
  gpus: GPUMetrics[]
  resources: ClientResourceStatus[]
}

export interface ClientResourceStatus {
  capability: ProviderInfo
  capacity: number
  inUse: number
  id: string
  name: string
  provider: Provider
  pipelines: string[]
  autoPipelines: boolean
  enabled: boolean
  health: NodeHealth
  blocked: boolean
  statusMessage: string
  busy: boolean
  runningPipeline: string
}

export interface ClientSoftware {
  version: string
  platform: string
  state: 'disabled' | 'idle' | 'downloading' | 'draining' | 'verifying' | 'failed' | 'rolled_back'
  progress?: number
  target?: string
  message?: string
}

export interface BundleFile {
  path: string
  size: number
  sha256: string
}

export interface ResourceBundle {
  id: string
  name: string
  version: string
  pipelines: BundleFile[]
  files: BundleFile[] | null
  requiredNodes?: string[]
  dependsOn?: string[]
}

export interface ServerCatalog {
  offers: ResourceBundle[]
  pipelineDescriptions?: Record<string, string>
  pending?: string[]
}

export interface Deployment {
  id: string
  source: string
  target: string
  names: string[]
  state: 'queued' | 'checking' | 'downloading' | 'verifying' | 'draining' | 'activating' | 'complete' | 'failed' | 'cancelled'
  total: number
  done: number
  reused: number
  message?: string
}

export interface ClientInfo {
  sync?: {
    resource: string
    acceptFrom?: string[]
    acceptServer?: boolean
    runtimeSha256?: string
    pluginPins?: Record<string, string>
    shareCache?: boolean
    offers?: ResourceBundle[]
    installed?: string[]
    index?: string
  }
  deployment?: Deployment
  software?: ClientSoftware
  latestVersion?: string
  clientId: string
  hostId: string
  workerUrl: string
  peerIp: string
  online: boolean
  stale: boolean
  lastHeartbeat: string | null
  system: SystemMetrics | null
  gpus: GPUMetrics[]
  resources: ClientResourceStatus[]
  resourceCount: number
  pipelineCount: number
  runningJobs: number
}

export interface NodeDiscoveryResponse {
  node: ClusterNode
  system: NodeSystemStats | null
  models: DiscoveredModel[]
  workflows: DiscoveredWorkflow[]
  warnings: string[]
  monitor: ClientMonitor | null
  imported: number
  updated: number
  existing: number
}

export interface NodeMonitorResponse {
  monitor: ClientMonitor | null
}

export interface PipelineCatalogEntry extends PipelineContract {
  revision: string
  name: string
  kind: PipelineKind
  provider: Provider
  description: string
  updatedAt: string
  onlineResources: number
  uploadResources: number
  resources: {
    clientId: string
    name: string
    status: NodeHealth | 'client_offline' | 'busy' | 'disabled' | 'blocked'
  }[]
}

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
  slotHeld?: boolean
  pipelineRevision: string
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
  clients: {
    total: number
    online: number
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
