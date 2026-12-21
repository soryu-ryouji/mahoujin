# Mahoujin 生成管线与执行协议

中心 API、Client 心跳和执行接口统一使用 v1。具体字段和调用方向见[跨进程协议](README.md)。

## 接入决策

| 要接入的能力 | 改动位置 | 资源边界 |
|---|---|---|
| 新的 ComfyUI 模型或图像、音效、3D 工作流 | 保存 API Format 模板，或创建命名管线 | 每个物理 `hostId` 一次一单 |
| ComfyUI 付费节点，例如 Gemini Nano Banana 3 | 在执行机配置专用手动资源和 Comfy 账户密钥 | 仍然占用该主机 |
| 独立语音服务、云端生成网关 | 实现本文的 `http-job` 协议，在 Client 配置 `[[resources]]` | 每池独立并发，不占用本地 GPU |
| 供应商原生接口、不同的生命周期 | 增加 Go Provider 或实现外部网关 | 由 Client 决定按主机互斥或按资源槽位并发 |

### 数据归属

- **管线**保存执行配置、输入约束和产物要求。`provider` 决定调用协议，`kind` 描述主产物。模型名放到后端配置或工作流中。
- **节点**声明能执行哪些管线。所有资源来自 Client 心跳，都出现在 `GET /api/v1/nodes`，匹配时同时检查管线名、Provider、产物类型、文件上传权限、健康状态、启用状态和容量。
- **任务**引用不可变版本。调度器从 `pipeline_revisions` 读取入队时的快照，重试与重启沿用相同配置。任务输入文件和产物由中心单独保存。
- **凭据**由 Client 从本地环境变量解析。不要将密钥放进 `config`、工作流、`parameters` 或 `input`。这些字段可经管理 API 读取，也可能保存在快照中。

## 中心 API

先启动配置好资源的 Client。`GET /api/v1/providers` 聚合已启用的资源，具体可用范围看 `GET /api/v1/nodes` 中的 `capability`。手动创建或更新管线时，Server 向已声明名称、后端和类型的 Client 验证配置，读取推断的输入约束。实际执行时 Client 再次校验。

请求体的机器可读定义见[创建管线](pipeline.v1.schema.json)和[提交任务](job.v1.schema.json)。这两份 JSON Schema 描述请求外层结构，Server 还会按实际后端、模板和输入契约检查。

所有管理请求使用中心 API token。`GET /api/v1/providers` 返回 `items` 数组。每项包含 `id`、`label`、`target`、`kinds`、`discovery`、`workflowWrite`、`fileUpload` 及可选 `example`。目录描述 Client 声明的能力并集，在线资源以 `/nodes` 为准。提交时必须有至少一个已启用资源同时声明管线、类型和所需的文件上传权限，否则返回 `409 provider_unavailable`。已入队任务在分配时会再次核验，忙碌时继续等待。

1. 用 `POST /api/v1/pipelines` 创建[示例语音管线](../server/examples/http-job-voice.pipeline.json)。先将示例模型替换为网关能识别的模型。`PUT /api/v1/pipelines/{name}` 是完整替换，保留 `name`、`provider`、`kind`，同时传入需要保留的契约和配置。
2. 用 `GET /api/v1/pipelines` 读取 `revision`、`inputSchema` 和 `outputs`。版本是管线名、后端、类型、配置和契约的 SHA-256 标识。仅修改管线描述不会改变版本。版本固定了执行定义，外部模型权重、第三方节点代码和服务实现仍由部署方维护。
3. 为 `POST /api/v1/jobs` 设置唯一 `Idempotency-Key`，发送[任务示例](../server/examples/http-job-voice.job.json)。可选传入顶层 `pipelineRevision`。它检查当前版本，不能请求任意历史版本。不传时采用 Server 本次读取到的版本。
4. 用 `GET /api/v1/jobs/{id}?wait=30` 等待终态。`GET /api/v1/jobs/{id}/pipeline` 返回该任务使用的定义。完成后按 `artifacts[].url` 鉴权下载。

| 情况 | HTTP 结果 |
|---|---|
| 首次受理 | `202` 并返回带 `pipelineRevision` 的任务 |
| 同键、同一规范化请求重放，包括相同内联文件 | `200` 返回原任务，即使管线已更新 |
| 同键更改参数、请求版本或重试次数 | `409 idempotency_conflict` |
| 新请求指定了过期版本 | `409 revision_conflict` |
| 管线后端未启用 | `409 provider_unavailable` |
| 输入类型、必填项、数值范围或模板校验失败 | `400 validation`，不入队 |

### 输入与输出

`inputSchema` 支持 JSON Schema 的有限子集。根对象需为 `type: object`，支持 `required`、`properties` 和布尔型 `additionalProperties`。属性支持 `description`、`string / number / integer / boolean / object / array`、数字 `minimum / maximum` 和字符串 `enum`。数组和对象只校验外层类型。ComfyUI 自动收集模板中的必填占位符，不猜测参数类型。若编写严格契约，需列出所有模板参数。

`outputs` 是必需产物的 MIME 类型列表，例如 `[{"mediaType":"audio/mpeg"}]`。未声明时允许后端决定格式。声明时每种类型至少应出现一次，允许额外的预览图等产物。缺少必需产物会使任务失败，不重投已执行的工作。

`data:<mime>;base64,...` 和 `file:<id>` 可用于嵌套输入。单文件上限为 16 MiB，整个 JSON 请求上限为 32 MiB。大批量输入可先分次调用 `POST /api/v1/files`，之后复用返回的引用。音频支持 WAV、MP3、FLAC、OGG、Opus 和 M4A 后缀推断，解码格式取决于目标工作流。ComfyUI 使用其 `/upload/image` 文件上传路径，目标版本需接受该音频文件。

## 本地和多机共享

普通工作流按节点和路径独立管理。手动管线可在多台机器的 `pipelines` 中显式声明。需要自动共享时，在兼容节点上保存相同的 API Format 文件，例如 `user/default/workflows/shared/sdxl-v1/icon.json`，开启自动发现。

共享环境名使用 1–64 位字母、数字、点、下划线或连字符，以字母或数字开头。共享标识覆盖完整相对路径、后端、类型、规范化模板和输入契约。只有内容一致才会共用带摘要后缀的名称。修改源文件会产生另一个名称，旧任务仍需要一台能接旧管线的节点。共享模板在中心只读。环境名是部署方对模型和自定义节点兼容性的声明，中心未检查模型文件哈希。

### 经 ComfyUI 使用付费节点

在 Client 的 TOML 文件中给付费工作流配置明确的管线列表。让本机环境变量 `COMFY_PARTNER_KEY` 保存 Comfy 账户密钥。只在可信工作流与可信执行机上使用。

```toml
[[resources]]
id = "partner"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
pipelines = ["banana3-image"]
auto_pipelines = false
comfy_api_key_env = "COMFY_PARTNER_KEY"
```

`banana3-image` 是示例手动管线名。需在中心创建 `provider=comfyui`、`kind=image` 的管线，将安装了相应节点的 ComfyUI 导出的 API Format 工作流放入 `config.workflow`。例如将 `GeminiNanoBanana3` 图像输出接到 `SaveImage`，把需要运行时填写的参数改成 `{{prompt}}` 等占位符。具体节点是否可用取决于目标机版本、账号和额度。

Client 仅在匹配已配置管线的 `POST /prompt` 上添加 `extra_data.api_key_comfy_org`，限制目标为回环地址或 HTTPS。此选项会给列表中的每条管线注入密钥。管线名用于路由，不能替代对工作流和管理员的信任。付费节点可能把输入发送到第三方并产生费用。不要让同一管线名同时指向不具备鉴权的资源。

## 远端 HTTP Job 网关

在 Client TOML 中添加以下资源。示例地址仅用于说明。`http-job` 是 Mahoujin 的异步协议，供应商原生 API 需要适配。没有配置资源池时，内置的 HTTP Job 后端不会出现在能力目录中。

```toml
[[resources]]
id = "studio"
provider = "http-job"
base_url = "https://studio.example.com/v1"
token_env = "STUDIO_TOKEN"
capacity = 3
kinds = ["audio"]
pipelines = ["voice-preview"]
```

地址需要 HTTPS，回环地址允许 HTTP。`token_env` 可省略，设置后环境变量必须非空。Client 对以下路径发送 `Authorization: Bearer <上游凭据>`，不跟随重定向。无论上游返回什么内容，都只向配置的基址发送请求。ID 使用 1–128 位字母、数字、点、下划线或连字符，以字母或数字开头。

| 相对基址的请求 | 网关行为和响应 |
|---|---|
| `GET /health` | 每次探测返回 2xx。探测不应发起推理或计费 |
| `POST /files` | 有参考文件时接收二进制正文、`Content-Type` 和 `X-File-Name`，返回 `{"reference":"input_1"}`，该值替换输入中的文件引用 |
| `POST /jobs` | 接收下面的 JSON，按 `Idempotency-Key` 去重，返回 `{"id":"remote_1"}` |
| `GET /jobs/{id}` | 返回 `{"status":"queued"}`、`running`、`failed`、`cancelled` 或下面的成功响应 |
| `GET /artifacts/{id}` | 返回非空二进制文件，每个最多 512 MiB，每个任务最多 64 个文件 |
| `DELETE /jobs/{id}` | 请求取消，响应体须包含已确认的终态 `cancelled`、`failed` 或 `succeeded`。仅返回已接收取消请求无法释放名额 |

提交示意如下。`jobId` 也是上游幂等键。网关需要持久化映射并对重放返回同一远端编号。

```json
{
  "jobId": "job_123",
  "pipeline": "voice-preview",
  "revision": "<完整管线版本>",
  "kind": "audio",
  "config": { "model": "example-tts", "parameters": { "format": "mp3" } },
  "input": { "text": "今天的天气很好。", "voice": "a", "speed": 1, "title": "voice-demo" }
}
```

成功响应中的产物 ID 在网关内唯一，需在中心重启后仍能读取。

```json
{"status":"succeeded","artifacts":[{"id":"audio_123","name":"voice.mp3","mediaType":"audio/mpeg"}]}
```

### 并发和恢复

`capacity` 取 1 到 128。同一账户共享额度的模型应放在同一个池中。只限制并发，不处理每分钟请求数或金额预算。`inUse` 包含运行中和保留的名额，SQLite 在认领时再次检查容量。

- 提交响应的 400、401、403、404、413、422、429 必须表示未接单。网关不能在已计费后返回这些状态。其他不确定响应、断线或无效编号会保留一个名额，不盲目重试。
- 重启后，有远端编号的任务继续跟踪。未确认提交或取消的远端任务会显示 `slotHeld=true`。保留 Client 上的原资源配置，核查网关中的任务 ID 和计费记录。确认已结束或从未接单后，在任务详情释放名额，或由管理员 `POST /api/v1/jobs/{id}/release-slot` 并提交 `{"confirmed":true}`。该操作只释放容量，不执行远端取消。
- 物理 GPU 继续按 `hostId` 加锁，状态不明时需核查整机再解锁。远端名额与主机锁彼此独立。

## 增加新的原生后端

在 Client 实现 [Provider](provider/provider.go) 的检查、提交、等待、下载和取消方法。定义 `Descriptor`、配置校验和可选的输入校验与模板推断。发现、工作流写入和文件上传能力由实现的接口推断。在 [Client 资源绑定处](../client/worker/bindings.go) 注册驱动并指定调度模型。Server 可以接收新的 Provider 和 kind，不需要增加厂商分支。同步供应商接口若没有可恢复的任务 ID，可通过持久化网关适配，避免进程重启后重复扣费。

可执行示例见[模拟远端服务的端到端测试](../server/internal/api/pool_test.go)和[资源池故障恢复测试](../server/internal/store/pools_test.go)。
