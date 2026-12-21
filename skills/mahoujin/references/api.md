# Mahoujin HTTP API

Base URL 为 `MAHOUJIN_URL`，例如 `http://192.168.1.10:8080`。除 `GET /api/v1/health` 外，下列管理接口都需要：

```http
Authorization: Bearer <MAHOUJIN_API_TOKEN>
```

也支持 `X-API-Key`，但 Skill 脚本固定使用 Bearer。不要把 client token 当作管理 token。

## 常用接口

| 方法与路径 | 用途 |
|---|---|
| `GET /api/v1/health` | 无需鉴权的健康检查 |
| `GET /api/v1/summary` | 客户端、主机、节点和任务统计 |
| `GET /api/v1/clients` | 客户端在线状态、资源和 GPU 快照 |
| `GET /api/v1/nodes` | 节点列表，返回 `{ "items": [...] }` |
| `POST /api/v1/nodes/{id}/check` | 立即检查一个节点 |
| `GET /api/v1/nodes/{id}/monitor` | 节点所属 client 的 GPU 快照 |
| `GET /api/v1/providers` | Client 上报的后端及能力并集。派单需同一资源匹配，检查节点的 `capability` |
| `GET /api/v1/jobs/{id}/pipeline` | 入队时固定的管线定义 |
| `GET /api/v1/pipelines` | 管线列表，返回 `{ "items": [...] }` |
| `POST /api/v1/pipelines` | 创建管线，仅管理员明确需要时使用 |
| `PUT /api/v1/pipelines/{name}` | 更新描述和 config；name/kind/provider 不可改 |
| `DELETE /api/v1/pipelines/{name}` | 删除未被节点或历史任务引用的管线 |
| `POST /api/v1/jobs` | 创建任务，必须携带 `Idempotency-Key` |
| `GET /api/v1/jobs?status=queued&limit=100` | 任务列表，limit 为 1～500 |
| `GET /api/v1/jobs/{id}` | 任务详情和产物；加 `?wait=<秒>` 可等待终态 |
| `POST /api/v1/jobs/{id}/cancel` | 取消排队或运行任务 |
| `GET /api/v1/artifacts/{id}/content` | 下载已集中保存的产物，支持 Range |
| `POST /api/v1/files` | 上传参考图等任务输入文件，返回 `file:<id>` |

节点是否可调度同时取决于：`enabled=true`、`health="online"`、`blocked=false`，以及 `pipelines` 包含目标管线。不要只看 client 在线就提交未知管线。

## 创建任务

请求头：

```http
Content-Type: application/json
Idempotency-Key: <本次任务唯一且不超过 128 字符的键>
```

请求体：

```json
{
  "pipeline": "comfyui-stable-audio-sfx",
  "input": {
    "prompt": "bright metallic chime",
    "negative": "",
    "seconds": 2,
    "seed": 12345,
    "title": "sfx-test"
  },
  "maxAttempts": 1
}
```

`input` 必须是 JSON 对象；省略时等价于 `{}`。`maxAttempts` 默认 1，允许 1～5，但只有 Provider 确定远端未接受工作的错误才可能重试，不是通用失败重跑次数。

新任务返回 HTTP `202`。使用同一个幂等键和相同语义 JSON 重试返回 HTTP `200` 及原任务，不会重复生成；同一个键用于不同参数返回 `409 idempotency_conflict`。对象键顺序和空白不影响语义比较。

```bash
curl --fail-with-body \
  -H "Authorization: Bearer $MAHOUJIN_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: project-sfx-0001' \
  --data-binary '{"pipeline":"comfyui-stable-audio-sfx","input":{"prompt":"bright metallic chime","negative":"","seconds":2,"seed":12345,"title":"sfx-test"},"maxAttempts":1}' \
  "$MAHOUJIN_URL/api/v1/jobs"
```

Windows 使用 `curl.exe`，或者优先用 Skill 自带脚本避免 JSON 转义差异。

## 参考图与文件输入

图像/3D 管线可以吃参考图。两种传法：

```json
// 内联：创建任务时自动落盘，适合 2 MB 以内的图
{"pipeline": "comfyui-trellis2-game-3d", "input": {"image": "data:image/png;base64,iVBORw0...", "title": "axe"}}

// 先上传再引用：适合大图，返回的 reference 直接放进 input
{"pipeline": "comfyui-trellis2-game-3d", "input": {"image": "file:file_4ca080943bc0cd58", "title": "axe"}}
```

上传接口接收 multipart 字段 `file`，或直接发原始字节并带 `X-File-Name`，单文件上限 16 MiB：

```bash
curl --fail-with-body -H "Authorization: Bearer $MAHOUJIN_API_TOKEN" \
  -F "file=@./reference.png" "$MAHOUJIN_URL/api/v1/files"
# => {"id":"file_...","name":"reference.png","mediaType":"image/png","size":1106832,"reference":"file:file_..."}
```

`file:<id>` 在任务调度到具体节点后才上传进该节点的 ComfyUI `input/` 目录，文件名是 `mj_<jobId>_<序号>.<ext>`，工作流里的 `{{image}}` 会被替换成它。任务详情返回的 `input.image` 保留 `file:<id>` 形式。

## 等待与下载

提交是异步的：`POST /api/v1/jobs` 立即返回 `202`，任务在中心队列里按主机排队，不会占用调用方连接。等待用长轮询：

```bash
# 阻塞到终态，或最多等 30 秒后返回当前状态；上限 60 秒
curl --fail-with-body -H "Authorization: Bearer $MAHOUJIN_API_TOKEN" \
  "$MAHOUJIN_URL/api/v1/jobs/$JOB_ID?wait=30"
```

返回仍是普通任务对象，`status` 为 `succeeded`、`failed`、`cancelled` 时说明已经结束；拿不到终态就再调一次，不要重复提交同一个任务。Skill 脚本的 `wait` / `generate` 已经封装这个循环，手写 HTTP 时才需要自己轮。

终态之外不要当成失败，也不要因为等待超时就重新提交。成功任务的 `artifacts[]` 包含：

```json
{
  "id": "artifact_...",
  "jobId": "job_...",
  "name": "sfx-test.mp3",
  "mediaType": "audio/mpeg",
  "size": 123456,
  "url": "/api/v1/artifacts/artifact_.../content",
  "createdAt": "..."
}
```

`url` 是同源相对地址。用管理 token 请求该 URL 即可下载，原生成节点离线也不影响。为防止 token 泄漏，不要接受任务响应中指向其他主机的绝对产物 URL。

## 错误格式

```json
{
  "error": {
    "code": "validation",
    "message": "具体原因"
  }
}
```

常见情况：

- `401`：token 错误或缺失。
- `404 not_found`：管线、任务或节点不存在。
- `409 revision_conflict` 表示请求的 `pipelineRevision` 已过期。重新获取管线并确认变更后再提交。
- `409 provider_unavailable` 表示后端未启用，请检查部署配置。
- `409 idempotency_conflict`：同一个幂等键对应了不同参数。
- `409 cancel_unconfirmed`：远端取消未确认。主机独占任务锁定主机，并发资源任务保留一个槽位，禁止自动解锁或释放槽位。
- `400 validation`：修正请求字段，不要重复发送相同错误请求。

`POST /hosts/{hostId}/unblock` 是人工安全操作，不属于普通生成流程。只有实际检查整台主机空闲且用户明确要求后才能调用。
