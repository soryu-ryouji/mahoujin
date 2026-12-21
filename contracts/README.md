# Mahoujin 跨进程协议

## 调用方向

- AI Agent、DSH、Web 只访问 Server 的 `/api/v1`，使用管理 token。参见[管线和任务协议](pipelines.md)。
- Client 向 `POST /api/v1/client/heartbeat` 发送 [v1 心跳](client-heartbeat.v1.schema.json)。[样例](client-heartbeat.v1.example.json)由两个程序的测试共用。
- Server 根据心跳调用 Client 的执行接口，Client 在本机解析上游地址、凭据和驱动。心跳和执行接口共用 `client_token`，应部署于同一可信网络。所有持有该 token 的执行机属于同一信任域。

## Client 更新协议

心跳的 `software` 描述平台、当前版本、更新状态和可选的目标版本、下载百分比及提示。`GET /api/v1/clients` 同时显示 `latestVersion`。心跳响应中，`update` 为适用的[签名清单](release/release.go)或 `null`，`restartReady` 为重启许可。

下载固定使用 `GET /api/v1/client/updates/{platform}/{sha256}` 与 Client token。`draining` 和 `verifying` 期间 Server 保持发布关系，暂停派单，仅在本 Client 没有启用的执行资源、运行中的任务、保留的槽位及关联的主机锁时返回 `restartReady=true`。Client 只接受本次心跳对应的许可。详见[发布步骤](../docs/client-updates.md)。

## 局域网资源包（可选）

[Server 资源目录](../docs/server-catalog.md)使用保留来源 `@server`（不是合法 Client ID）。`sync.acceptServer` 允许目标接收中心签名清单，`sync.runtimeSha256` 额外固定允许解压的归档，`sync.shareCache` 允许按授权提供已安装的中心文件。`pull.mirror` 和 `endpoint` 只用于直传加速；目标向本机配置的 Server 发起 `GET /api/v1/client/blobs/{部署ID}/{sha256}` 时需 Client token、单段 Range 及绑定票据、部署、目标和摘要的 `X-Mahoujin-Proof`。中心凭据绝不发给镜像。中心目录允许只有文件、没有管线的包；Client 的独立 `offers` 仍须有正式管线且不允许可执行归档。

中心清单的 `dependsOn` 是直接依赖的清单摘要列表，和 `requiredNodes` 一样参与清单摘要与签名。目录本身不指定机器。管理员为在线 Client 选择包时，Server 按依赖在前的顺序去重，将展开后的版本列表持久化到计划中并通过心跳交付。中心允许只有依赖的组合包；独立 Client 来源不允许声明包依赖。Client 校验合并后的全部依赖，缺少指定版本时拒绝激活。

`plugins/<名称>/plugin.zip` 与同目录的所有 `.whl` 须在同一包内，必须声明要验证的节点。目标通过 `sync.pluginPins` 上报允许的相对路径和 SHA-256，逐插件精确匹配完整文件集；不传本机 Python 路径、pip 参数或命令。首次安装和重启后都须通过 ComfyUI 节点检查。

心跳 `sync` 上报资源、接受来源、可共享的清单、已安装清单摘要和部署进度。响应 `sync.grants` 供源端临时授权，`sync.pull` 供目标按固定清单下载。目标报告 `draining` 后 Server 禁用派单，复用 Client 更新的空闲检查，只有响应 `sync.activate` 匹配当前计划 ID 才能切换。管理接口和监控不返回授权票据。字段见 [bundle](bundle/bundle.go)、[部署说明](../docs/lan-deployment.md)。

Client 之间仅通过 `GET /worker/v1/blobs/{sha256}` 按摘要和 HTTP Range 请求数据，不能指定文件路径。独立同步密钥用于 HMAC-SHA256 校验；清单绑定源 ID 和版本摘要，直传凭证绑定部署票据、来源、目标、内容摘要与分钟时间窗。源只接受最近 35 秒内确认过、且包含该文件的部署授权。与 Server 的心跳和常规 worker 操作仍使用原 `client_token`，它不能用于直传下载。

## 能力与调度

每次心跳提供完整资源清单。未声明资源的 Client 可以只上报监控数据。只要有资源，`workerUrl` 就必须是 Server 可访问的 HTTP(S) 根地址。资源由 `clientId + resource.id` 唯一确定。`binding` 是 Client 生成的配置指纹，不承担鉴权功能。

| 资源字段 | 含义 |
|---|---|
| `provider` 与 `capability.id` | 驱动标识，两者必须相同 |
| `capability.kinds` | 该资源开放的生成类型 |
| `publications` | 该资源完整的文件管线清单。每项含 `name`、`digest`，首次或变化时还含 `definition`（[格式](pipeline.v1.schema.json)） |
| `autoPipelines` 与 `capability.discovery` | 同时开启后，Client 可报告本机可执行的工作流和输入约束 |
| `capability.fileUpload` | 是否允许上传任务参考文件 |
| `capability.target = host` | 每个 `hostId` 最多一个 GPU 任务。容量为 1 |
| `capability.target = slots` | 每个资源最多 `capacity` 个任务，范围为 1–128。与 GPU 互不占用 |
| `enabled` | 关闭后不参与派单，Client 拒绝调用 |

Server 只收录 Client 发布的定义。`digest` 覆盖名称、后端、类型、说明、配置和输入输出契约。成功确认后 Client 可省略相同定义的正文，Server 未记录对应摘要时返回 409，Client 下一次发送完整定义。冲突通过 `warnings` 告知，冲突资源不参与该管线调度。移除或改名须上报新的清单，心跳超时仅影响可用状态。

`GET /api/v1/providers` 给出已启用资源的能力并集。单个资源的权限以 `GET /api/v1/nodes` 中的 `capability` 为准。撤回资源、变更绑定或心跳超时后，存在运行中或占位任务的原节点先停用，直到任务结束或管理员确认释放。建议等在途任务结束后再重启 Client 或切换上游。

## Server 调用 Client

`POST <workerUrl>/worker/v1/resources/<id>/<操作>`，请求头包括 `Authorization: Bearer <client_token>` 和 `X-Mahoujin-Binding: <binding>`。接口仅允许下表中的操作。JSON 定义见 [Request 和 Response](provider/provider.go)。Client 不接收 Server 提供的上游 URL 或上游凭据。

| 操作 | 请求 | 成功响应 |
|---|---|---|
| `check` | `{}` | `{}` |
| `discover` | `{}` | `discovery` 含 Client 命名的工作流、说明、配置及输入约束。仅 `workflowsComplete=true` 的结果可撤回缺失项 |
| `upload?name=...` | 二进制文件和 Content-Type | `fileName` |
| `submit` | `jobId`、`pipeline` 快照、`input` | `remoteId` |
| `wait` | `remoteId` | `artifacts`，Client 负责轮询上游 |
| `cancel` | `remoteId` | `{}` |
| `download` | `artifact` | 二进制流，成功完成后带 HTTP 尾部字段 `X-Mahoujin-Complete: 1` |

驱动异常使用 HTTP 200 JSON 的 `error` 和 `code` 传递。`safe` 和 `retryable` 表示确定未接单，只有后者可自动重试。`terminal` 表示上游已结束。`unknown`、提交中断或响应丢失按状态不确定处理。有 `remoteId` 的失败提交必须先尝试取消。下载中断或缺少完成标志时丢弃未完成产物。
