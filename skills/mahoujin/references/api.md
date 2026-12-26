# Mahoujin HTTP 接口参考

读取当前 [SKILL.md](../SKILL.md#连接) 中 `token=` 后的明文个人令牌或管理员密钥，只访问其中指定的内网 Server。除健康检查外，在请求头中发送 `Authorization: Bearer <个人令牌或管理员密钥>`。包括上传和下载在内的全部请求均禁止跟随重定向。JSON 使用 UTF-8，文件按二进制处理。

## 查询能力

`GET /api/v1/pipelines` 返回 `{ "items": [...] }`。按需在结果中筛选 `kind`、`provider`，无需对每条管线单独请求。只保留候选管线的必要字段，不要向对话中转储无关目录。

| 字段 | 含义 |
|---|---|
| `name`、`alias`、`description` | 调用名、可选显示名、用途说明。任务提交用 `name`。 |
| `kind`、`provider` | 产物类型（如 `image`、`3d`、`audio`）及执行后端。 |
| `inputSchema`、`outputs` | 输入契约、预期输出。核对必填项、类型、范围及是否接受额外字段。目录不提供工作流配置。 |
| `revision` | 调用版本，可传给 `pipelineRevision`。 |
| `onlineResources`、`uploadResources` | 在线资源数、可接收文件的在线资源数。忙碌的机器可能仍需排队。 |

- `GET /api/v1/health` 公开检查连通性。需要确认凭据时调用 `GET /api/v1/me`，响应中的 `id`、`username` 和 `role` 表示当前账户。
- 普通账户可用 `GET /api/v1/summary` 查看整体统计，`GET /api/v1/providers` 查看后端能力。
- 仅管理员可用 `GET /api/v1/clients`、`GET /api/v1/nodes` 和 `GET /api/v1/nodes/{id}/monitor` 查看执行机和节点详情。生成任务无需这些接口。

## 参考文件

`POST /api/v1/files` 支持两种请求体：

- `multipart/form-data`：字段名 `file`，附文件名和实际文件内容。
- 原始文件字节：`Content-Type` 设为实际媒体类型，例如 `image/png`，`X-File-Name` 传文件名。

成功返回 `201`，例如：

```json
{"id":"file_abc","name":"reference.png","mediaType":"image/png","size":1106832,"reference":"file:file_abc"}
```

将完整 `reference` 用作输入值，不是 `id`、本地路径或网络 URL。也可在创建任务时直接传 `data:<媒体类型>;base64,<内容>`。两种方式的单文件上限均为 16 MiB；创建任务的整个 JSON 请求体上限为 32 MiB，内联编码会增加体积。只传管线允许且用户授权的文件。

## 创建任务

```http
POST /api/v1/jobs HTTP/1.1
Authorization: Bearer <个人令牌或管理员密钥>
Content-Type: application/json
Idempotency-Key: <本次请求的唯一键>
```

请求体见 [管线示例](comfyui.md)。顶层字段：

- `pipeline`：当前目录的 `name`。`input`：符合该管线契约的 JSON 对象，不是字符串或工作流定义。
- `pipelineRevision`：可选，取自同一条管线的 `revision`；不填则按提交时的当前版本入队。
- `maxAttempts`：可选，整数 1–5，默认 1。只有后端能确认任务未被远端接受时才可能重试，不是失败后自动重跑的次数。

幂等键必填，建议使用不超过 128 字节的随机 ASCII 标识。首次创建返回 `202` 和任务对象。同一账户使用相同键、相同请求返回 `200` 和原任务。提交结果不确定时，保留原始请求体（包括原文件引用或原内联数据）、版本和幂等键，不要重传文件换引用后再重试。切换账户后无法复用原文件引用或重试原任务。

## 查询、等待、取消

- `GET /api/v1/jobs/{id}` 返回任务对象。`?wait=30` 最多等 30 秒或到达终态；`wait` 为非负整数秒，上限 60。HTTP 超时应大于等待时间。若仍未结束，可继续查询同一 ID。
- 查询进度时直接请求 `GET /api/v1/jobs/{id}`，不加 `wait`。`running` 任务可能有 `progress`，包含阶段 `stage`（`submitting`、`waiting`、`executing`、`saving`）、可选的工作流节点 `node` / `nodeType` 和进度时间 `updatedAt`。仅在 `max > 0` 时报告当前节点 `value / max`，不要当作整个任务的完成度或预计剩余时间；完成以 `status` 为准。
- `GET /api/v1/jobs?mine=true&status=running&limit=100` 返回自己的任务 `items[]`，`limit` 为 1–500。普通账户只能查询自己的任务。管理员省略 `mine=true` 可查看全站完整任务记录和产物，指定后仅查看本人任务。
- `POST /api/v1/jobs/{id}/cancel` 无需请求体，仅在用户明确要求时取消指定任务，以返回状态为准。

任务对象包含 `id`、`status`、`pipeline`、`pipelineRevision`、`nodeId`、`error`、`artifacts` 等字段。`queued`、`running` 是非终态；`succeeded`、`failed`、`cancelled` 是终态。HTTP 请求成功不代表推理成功。

## 下载产物

仅从 `succeeded` 任务的 `artifacts[]` 选取所需产物。单条记录示意：

```json
{"id":"artifact_xyz","jobId":"job_abc","name":"coin.mp3","mediaType":"audio/mpeg","size":123456,"url":"/api/v1/artifacts/artifact_xyz/content"}
```

`GET /api/v1/artifacts/{id}/content` 使用产物 ID，返回原文件字节，支持 HTTP Range。用产物 ID 在固定 Server 上构造路径，不向外部地址发送凭据。文件名不可作为路径直接拼接。拒绝目录穿越和未授权覆盖。核对完整文件大小与 `size`，中断时重新下载原产物，不重复创建任务。

只需浏览图片时可加 `?size=128` 或 `?size=480`，按最长边等比缩小，预览沿用原图权限。按响应的 `Content-Type` 识别 JPEG 或 PNG。预览大小与原文件的 `size` 无关。交付文件、使用参考图或核对原图时省略 `size`。

## 错误

错误体通常为 `{"error":{"code":"validation","message":"具体原因"}}`。

| 响应 | 处理 |
|---|---|
| `400 validation` / `idempotency_required` | 检查契约、JSON 类型及幂等键。 |
| `401` | 凭据无效或账户已停用、过期。提示用户核对当前 `SKILL.md` 的 `token=` 配置和账号状态，不要求回传密钥。 |
| `403` | 当前角色无权操作。普通用户可改用管线目录和总体统计，不要换用管理员密钥。 |
| `404` | 核对管线名、任务 ID 或产物 ID，并确认使用了创建任务的账户。 |
| `409 revision_conflict` | 重新读取目录并核对变更，不静默改用新版本。 |
| `409 provider_unavailable` | 没有同时满足管线、类型和文件权限的可用资源。 |
| `409 idempotency_conflict` | 键已用于不同请求；先查原任务，不自动换键重投。 |
| `409 cancel_unconfirmed` | 远端取消未确认；告知用户，不解锁或释放名额。 |
| `413` | 减小输入体积；必要时先单独上传而非内联。 |
| `415 unsupported_preview` | 当前文件不支持生成预览。用户需要原图时去掉 `size` 获取原文件。 |
