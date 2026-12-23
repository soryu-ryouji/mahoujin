# Mahoujin 生成管线与执行协议

管线 JSON、模型与依赖均由 [Server 资源目录](../docs/server-catalog.md) 管理。执行机从[心跳](README.md)领取版本和安装计划。每个 Client 对接一个 ComfyUI，按 `hostId` 互斥。

## 数据归属

- **管线**保存执行配置、输入约束和产物要求。`provider` 决定调用协议，`kind` 描述主产物。模型名放到后端配置或工作流中。
- **节点**的地址由 Client 回报。Server 根据分配、激活确认和资源策略建立 `GET /api/v1/nodes` 中的管线路由。派单同时检查版本、上传权限、健康状态和占用情况。
- **任务**引用不可变版本。调度器从 `pipeline_revisions` 读取入队时的快照，重试与重启沿用相同配置。任务输入文件和产物由中心单独保存。
- **凭据**单独配置在对应进程的环境中。不要将密钥放入 `config`、工作流、`parameters` 或 `input`。这些字段可能保存在任务快照中。

## 发布和调用

1. 在 Server 为每条 ComfyUI 管线准备一份符合[管线契约](pipeline.v1.schema.json)的 JSON，把 API Format 工作流放入 `config.workflow`。在 `runtime.toml` 的 `[[runtime.comfyui.pipelines]]` 块用 `file` 引用该 JSON，按需添加 `depends_on`。参考[内置管线](../server/deploy/assets/comfyui/README.md)。在 Web 为在线 Client 分配管线，待节点和模型验证完成。
2. 调用方携带个人令牌 请求 `GET /api/v1/pipelines`，一次获取 `items` 中的全部管线。根据 `description`、`alias`、`kind` 和 `provider` 判断用途，查看 `resources` 与 `onlineResources`，需上传文件时确认 `uploadResources`。离线项保留，忙碌仍算在线。目录省略执行配置和内部地址。读取 `revision`、`inputSchema` 和 `outputs`。版本是管线名、后端、类型、配置和契约的 SHA-256 标识；`alias` 和 `description` 是展示元数据，修改它们会更新发布摘要并同步显示，但不改变执行版本。版本固定了执行定义，外部模型权重、第三方节点代码和服务实现仍由部署方维护。
3. 为 `POST /api/v1/jobs` 设置账号内唯一 `Idempotency-Key`，发送管线名 `pipeline` 和匹配输入契约的 `input`。可选传入顶层 `pipelineRevision`。它检查当前版本，不能请求任意历史版本。不传时采用 Server 本次读取到的版本。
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

Server 在读取目录时检查 API Format 节点的 `class_type` 和 `inputs`，把模板中的 `{{prompt}}` 等占位符名称补入必填项，再计算摘要。显式声明的参数类型和约束会保留。Client 使用收到的完整契约验证执行版本。

`inputSchema` 支持 JSON Schema 的有限子集。根对象需为 `type: object`，支持 `required`、`properties` 和布尔型 `additionalProperties`。属性支持 `description`、`string / number / integer / boolean / object / array`、数字 `minimum / maximum` 和字符串 `enum`。数组和对象只校验外层类型。ComfyUI 自动收集模板中的必填占位符，不猜测参数类型。若编写严格契约，需列出所有模板参数。

`outputs` 是必需产物的 MIME 类型列表，例如 `[{"mediaType":"audio/mpeg"}]`。未声明时允许后端决定格式。声明时每种类型至少应出现一次，允许额外的预览图等产物。缺少必需产物会使任务失败，不重投已执行的工作。

`data:<mime>;base64,...` 和 `file:<id>` 可用于嵌套输入。单文件上限为 16 MiB，整个 JSON 请求上限为 32 MiB。大批量输入可先分次调用 `POST /api/v1/files`，之后复用返回的引用。音频支持 WAV、MP3、FLAC、OGG、Opus 和 M4A 后缀推断，解码格式取决于目标工作流。ComfyUI 使用其 `/upload/image` 文件上传路径，目标版本需接受该音频文件。

上传和内联素材均归属创建者。ComfyUI 的 `LoadImage`、`LoadImageMask` 和 `LoadAudio` 如果通过参数接收文件，模板应使用完整占位符，调用方提交本账号的 `file:` 引用或 `data:` 内联内容。不能直接传执行机文件名。目录中写死的公共素材仍可使用。自定义加载节点由部署方审查，避免把用户输入直接当作共享执行机路径。

## 多机共享

每个 JSON 文件定义一条管线。`name` 是对外调用名，`alias` 是可选的显示别名（最多 80 字，可写中文），`description` 用 1–500 字说明用途、输入方式和产物，供网页和 AI 理解。界面显示 `alias`，没有时回退到 `name`；提交任务和查询节点只能用 `name`。Server 加载目录时检查同名管线的定义是否一致（含 `alias` 和 `description`）。多台机器可以分配同一条管线，只有完整安装了指定版本并通过校验的机器可以接单。

管理员可以在 Web 追加、替换或清空分配。撤下管线不会删除本地模型、历史产物或任务快照。Server 重启后等待执行机重新确认路由。排队中的任务保留原版本，需要仍提供该版本的资源才能执行。更改工作流前应先处理相关队列。
