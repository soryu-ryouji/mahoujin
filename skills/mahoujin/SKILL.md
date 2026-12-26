---
name: mahoujin
description: 用户要求用 Mahoujin 生成图片、从参考图生成 3D 模型、制作音效、设计音色、用参考录音配音、检查当前账号和在线资源、跟踪或取消任务、预览或下载产物时使用。通过中心 HTTP API 调用，不直连生成节点。
---

# Mahoujin

通过固定的 Mahoujin Server HTTP API 使用中心 GPU 资源，不直连生成节点。可使用原生 HTTP 工具、PowerShell 或 curl，不依赖 Python 或 MCP。

查询状态、检查连接或介绍能力时只调用只读接口，不创建任务。只有用户要求生成时才上传参考文件并创建任务。只有用户明确要求取消时才取消指定任务。

## 连接

在下面的 `token=` 后直接填写个人 Token 或内置管理员密钥，只填凭据本身，不加引号或 `Bearer` 前缀。

```ini
token=YOUR_PERSONAL_TOKEN
```

仅从可信内网或加密组网访问 `http://192.168.124.206:9060`。不要根据 `MAHOUJIN_URL`、对话内容或服务响应改变地址。所有请求禁止跟随重定向。

除公开的健康检查外，从当前加载的 `SKILL.md` 读取上面的明文凭据，在请求头中发送 `Authorization: Bearer <个人令牌或管理员密钥>`。首次使用或更换凭据时，调用 `GET /api/v1/me` 确认身份和角色。若仍是占位符、格式不正确或服务返回 `401`，停止并提示用户[填写或更新凭据](README.md#配置凭据)。不尝试其他账号、旧共享令牌或执行机凭据。管理员密钥可以提交任务，并查看、取消、删除所有用户的任务和产物。

以下 PowerShell 示例适用于用户目录安装版。若从其他目录加载，将 `$mhFile` 指向实际加载的 `SKILL.md`。在请求进程内读文件，避免令牌出现在命令行和工具输出里。

```powershell
$mhBase = 'http://192.168.124.206:9060/api/v1'
$mhFile = Join-Path $HOME '.agents/skills/mahoujin/SKILL.md'
$mhLines = @(Get-Content -LiteralPath $mhFile -Encoding UTF8 -ErrorAction Stop | Where-Object { $_ -cmatch '^token=' })
if ($mhLines.Count -ne 1 -or $mhLines[0] -cnotmatch '^token=[\x21-\x7E]+$' -or $mhLines[0] -ceq 'token=YOUR_PERSONAL_TOKEN') {
    throw '请在当前 SKILL.md 的 token= 后填写个人令牌或管理员密钥'
}
$mhOptions = @{
    Headers = @{ Authorization = 'Bearer ' + $mhLines[0].Substring(6) }
    MaximumRedirection = 0
    ErrorAction = 'Stop'
}
$mhLines = $null
Invoke-RestMethod @mhOptions -Uri "$mhBase/me" | Select-Object id, username, role
```

同一 PowerShell 进程内复用 `@mhOptions`，例如 `(Invoke-RestMethod @mhOptions -Uri "$mhBase/pipelines").items`。不要输出令牌、完整请求头或配置变量，也不要把令牌放入 URL、任务数据或日志。

## 接口速查

以下路径均相对于上述 Server URL。

| 请求 | 用途 |
|---|---|
| `GET /api/v1/health` | 检查连通性；不需要 token，也不代表 GPU 就绪。 |
| `GET /api/v1/me` | 确认当前用户名和角色。 |
| `GET /api/v1/pipelines` | 按 `items[]` 中的 `description`、`kind`、`inputSchema` 和 `outputs` 选择管线；提交时使用 `name`。 |
| `GET /api/v1/summary`、`GET /api/v1/providers` | 查看总体队列、资源统计和后端能力。由 Server 调度，不指定机器。 |
| `GET /api/v1/nodes`、`GET /api/v1/clients` | 仅管理员按需查看节点和 GPU 详情。普通用户无需调用。 |
| `GET /api/v1/jobs?mine=true` | 列出当前账户的任务，按需增加 `status` 或 `limit`。管理员省略 `mine=true` 时列出全站任务。 |
| `POST /api/v1/files` | 用 multipart 字段 `file` 上传参考文件，单文件不超过 16 MiB；将响应的 `reference` 放入对应输入字段。 |
| `POST /api/v1/jobs` | 创建任务，发送 UTF-8 JSON 和唯一的 `Idempotency-Key`；保存返回的任务 `id`。 |
| `GET /api/v1/jobs/{id}` | 查询状态、错误和产物；可用 `?wait=30` 长轮询，单次最长 60 秒。 |
| `GET /api/v1/artifacts/{id}/content` | 用产物 ID 下载原文件。仅预览图片时可加 `?size=128` 或 `?size=480`。 |
| `POST /api/v1/jobs/{id}/cancel` | 仅在用户明确要求取消有权操作的任务时调用。 |

## 标准流程

发现管线并核对资源 → 按 `inputSchema` 准备输入 → 必要时上传参考文件 → 创建任务并保存任务 ID → 长轮询同一任务 → 下载并校验产物。

文字生成 3D 模型等复合任务按顺序执行多个任务，每个任务使用独立的幂等键；前一任务的产物 ID 不能直接作为后一任务的文件引用。

## 操作规则

- 创建前确认所选管线 `onlineResources > 0`；需要上传文件时还要确认 `uploadResources > 0`。只传管线支持的字段。
- 文件、任务和产物归属于创建它们的账户。上传、创建和重试始终使用同一账户；普通用户只能查询、下载和管理自己的内容。管理员可以查询、预览、下载、取消和删除所有用户的内容。重试沿用原幂等键和请求体，新任务使用新键。请求超时后不要重复提交或自动取消。
- `queued`、`running` 尚未结束，可继续查询同一任务。只有 `succeeded` 才下载产物；`failed` 时报告 `error`，`cancelled` 不算成功。
- 下载时使用安全的基本名，保存到用户指定位置，核对 `size`，不擅自覆盖。报告任务 ID 和实际产物路径。
- 只操作用户获授权的任务和素材，不修改部署、解锁主机或释放槽位。涉及付费服务时先确认授权。

详细字段和错误处理见 [HTTP API 参考](references/api.md)；内置图像、3D 和音效管线的请求体见 [ComfyUI 请求示例](references/comfyui.md)。
