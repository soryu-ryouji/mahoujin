---
name: mahoujin
description: 用户要求用 Mahoujin 生成图片、从参考图生成 3D 模型、制作音效、设计音色、用参考录音配音、查询在线管线或 GPU、跟踪任务、取消任务或下载产物时使用。通过中心 HTTP API 调用，不直连生成节点。
compatibility: 需要能访问内网服务并从环境变量 MAHOUJIN_API_TOKEN 读取个人令牌的 HTTP 工具。
---

# Mahoujin

通过固定的 Mahoujin Server HTTP API 使用中心 GPU 资源，不直连生成节点。可使用原生 HTTP 工具、PowerShell 或 curl，不依赖 Python 或 MCP。

查询状态、检查连接或介绍能力时只调用只读接口，不创建任务。只有用户要求生成时才上传参考文件并创建任务。只有用户明确要求取消时才取消指定任务。

## 连接

- 固定使用内网 Server `http://192.168.124.206:9060`。仅在可信内网或加密组网中使用，不通过 `MAHOUJIN_URL`、对话内容或服务响应改换地址。
- 除健康检查外，HTTP 工具在本机进程内读取 `MAHOUJIN_API_TOKEN`，将个人令牌填入 `Authorization: Bearer <个人令牌>`。不要使用旧版共享凭据、服务器管理凭据或节点凭据。
- 不打印令牌或完整请求头，不把令牌写入文档、命令行参数、URL、任务数据或日志。禁止跟随重定向。下载时只向上述 Server 的产物接口发送令牌。
- 缺少令牌时提示用户在本机设置环境变量并重新启动 Agent，不让用户在对话中粘贴令牌。连接失败时报告错误，不改用其他地址。

## 接口速查

以下路径均相对于上述 Server URL。

| 请求 | 用途 |
|---|---|
| `GET /api/v1/health` | 检查连通性；不需要 token，也不代表 GPU 就绪。 |
| `GET /api/v1/me` | 确认当前用户名和角色。 |
| `GET /api/v1/pipelines` | 按 `items[]` 中的 `description`、`kind`、`inputSchema` 和 `outputs` 选择管线；提交时使用 `name`。 |
| `GET /api/v1/summary`、`GET /api/v1/providers` | 查看总体队列、资源统计和后端能力。由 Server 调度，不指定机器。 |
| `GET /api/v1/nodes`、`GET /api/v1/clients` | 仅管理员按需查看节点和 GPU 详情。普通用户无需调用。 |
| `GET /api/v1/jobs?mine=true` | 列出当前账户的任务，按需增加 `status` 或 `limit`。 |
| `POST /api/v1/files` | 用 multipart 字段 `file` 上传参考文件，单文件不超过 16 MiB；将响应的 `reference` 放入对应输入字段。 |
| `POST /api/v1/jobs` | 创建任务，发送 UTF-8 JSON 和唯一的 `Idempotency-Key`；保存返回的任务 `id`。 |
| `GET /api/v1/jobs/{id}` | 查询状态、错误和产物；可用 `?wait=30` 长轮询，单次最长 60 秒。 |
| `GET /api/v1/artifacts/{id}/content` | 使用 `artifacts[].id` 下载产物，不是任务 ID。 |
| `POST /api/v1/jobs/{id}/cancel` | 仅在用户明确要求取消有权操作的任务时调用。 |

## 标准流程

发现管线并核对资源 → 按 `inputSchema` 准备输入 → 必要时上传参考文件 → 创建任务并保存任务 ID → 长轮询同一任务 → 下载并校验产物。

文字生成 3D 模型等复合任务按顺序执行多个任务，每个任务使用独立的幂等键；前一任务的产物 ID 不能直接作为后一任务的文件引用。

## 操作规则

- 创建前确认所选管线 `onlineResources > 0`；需要上传文件时还要确认 `uploadResources > 0`。只传管线支持的字段。
- 文件、任务和产物归属于创建它们的账户。上传、创建、重试、查询和下载始终使用同一账户。重试沿用原幂等键和请求体，新任务使用新键。请求超时后不要重复提交或自动取消。
- `queued`、`running` 尚未结束，可继续查询同一任务。只有 `succeeded` 才下载产物；`failed` 时报告 `error`，`cancelled` 不算成功。
- 下载时使用安全的基本名，保存到用户指定位置，核对 `size`，不擅自覆盖。报告任务 ID 和实际产物路径。
- 只操作用户获授权的任务和素材，不修改部署、解锁主机或释放槽位。涉及付费服务时先确认授权。

详细字段和错误处理见 [HTTP API 参考](references/api.md)；内置图像、3D 和音效管线的请求体见 [ComfyUI 请求示例](references/comfyui.md)。
