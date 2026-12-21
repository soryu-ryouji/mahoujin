# Mahoujin 跨进程协议

## 调用方向

- AI Agent、DSH、Web 只访问 Server 的 `/api/v1`，使用管理 token。参见[管线和任务协议](pipelines.md)。
- Client 向 `POST /api/v1/client/heartbeat` 发送 [v1 心跳](client-heartbeat.v1.schema.json)。[样例](client-heartbeat.v1.example.json)由两个程序的测试共用。
- Server 根据心跳调用 Client 的执行接口，Client 在本机解析上游地址、凭据和驱动。心跳和执行接口共用 `client_token`，应部署于同一可信网络。所有持有该 token 的执行机属于同一信任域。

## 能力与调度

每次心跳提供完整资源清单。未声明资源的 Client 可以只上报监控数据。只要有资源，`workerUrl` 就必须是 Server 可访问的 HTTP(S) 根地址。资源由 `clientId + resource.id` 唯一确定。`binding` 是 Client 生成的配置指纹，不承担鉴权功能。

| 资源字段 | 含义 |
|---|---|
| `provider` 与 `capability.id` | 驱动标识，两者必须相同 |
| `capability.kinds` | 该资源开放的生成类型 |
| `pipelines` | 手动允许的管线名。Server 持有实际定义和版本 |
| `autoPipelines` 与 `capability.discovery` | 同时开启后，Client 可报告本机可执行的工作流和输入约束 |
| `capability.fileUpload` 与 `capability.workflowWrite` | 分别控制任务参考文件上传和工作流写入 |
| `capability.target = host` | 每个 `hostId` 最多一个 GPU 任务。容量为 1 |
| `capability.target = slots` | 每个资源最多 `capacity` 个任务，范围为 1–128。与 GPU 互不占用 |
| `enabled` | 关闭后不参与派单，Client 拒绝调用 |

`GET /api/v1/providers` 给出已启用资源的能力并集。单个资源的权限以 `GET /api/v1/nodes` 中的 `capability` 为准。撤回资源、变更绑定或心跳超时后，存在运行中或占位任务的原节点先停用，直到任务结束或管理员确认释放。建议等在途任务结束后再重启 Client 或切换上游。

## Server 调用 Client

`POST <workerUrl>/worker/v1/resources/<id>/<操作>`，请求头包括 `Authorization: Bearer <client_token>` 和 `X-Mahoujin-Binding: <binding>`。接口仅允许下表中的操作。JSON 定义见 [Request 和 Response](provider/provider.go)。Client 不接收 Server 提供的上游 URL 或上游凭据。

| 操作 | 请求 | 成功响应 |
|---|---|---|
| `check` | `{}` | `{}` |
| `discover` | `{}` | `discovery` 含工作流配置和输入约束 |
| `validate` | `pipeline` | 可选 `schema` |
| `workflow` | `fileName`、`workflow`、`overwrite` | `{}` |
| `upload?name=...` | 二进制文件和 Content-Type | `fileName` |
| `submit` | `jobId`、`pipeline` 快照、`input` | `remoteId` |
| `wait` | `remoteId` | `artifacts`，Client 负责轮询上游 |
| `cancel` | `remoteId` | `{}` |
| `download` | `artifact` | 二进制流，成功完成后带 HTTP 尾部字段 `X-Mahoujin-Complete: 1` |

驱动异常使用 HTTP 200 JSON 的 `error` 和 `code` 传递。`safe` 和 `retryable` 表示确定未接单，只有后者可自动重试。`terminal` 表示上游已结束。`exists` 表示工作流重名。`unknown`、提交中断或响应丢失按状态不确定处理。有 `remoteId` 的失败提交必须先尝试取消。下载中断或缺少完成标志时丢弃未完成产物。
