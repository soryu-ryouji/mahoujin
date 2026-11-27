# Mahoujin Controller

Go 实现的中心调度器。客户端只依赖 HTTP，不需要在 DSH 或生成电脑上安装本项目组件。

## 运行配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `MAHOUJIN_ADDR` | `127.0.0.1:8080` | HTTP 监听地址；非回环地址必须配置 token |
| `MAHOUJIN_API_TOKEN` | 空 | API Bearer token；空值仅允许回环监听 |
| `MAHOUJIN_DATA_DIR` | `./data` | SQLite、生成产物和主机锁数据目录 |
| `MAHOUJIN_DATABASE` | `<data>/mahoujin.db` | 可选的独立 SQLite 路径 |
| `MAHOUJIN_WEB_DIR` | 程序旁的 `web/` | 可选的 Vue `dist` 目录；未设置时自动加载包含 `index.html` 的程序旁 `web/`，没有则不托管前端 |

`--host` 和 `--port` 分别覆盖 `MAHOUJIN_ADDR` 中的主机和端口；未提供时沿用环境变量，默认是 `127.0.0.1:8080`。支持 IPv4、主机名和 IPv6，例如 `--host ::1 --port 8080`。`--token` 覆盖 `MAHOUJIN_API_TOKEN`，未提供时沿用环境变量。

只运行一个 Controller 实例。当前没有多 Controller lease/fencing，不支持多个实例共享同一数据库。

```powershell
go build -o mahoujin.exe ./cmd/controller

$env:MAHOUJIN_WEB_DIR = '../web/dist'
./mahoujin.exe --host 0.0.0.0 --port 8080 --token '替换为足够长的随机 token'
```

命令行中的 token 可能留在终端历史或被进程查看工具显示，共享机器上建议改用 `MAHOUJIN_API_TOKEN`。HTTP 默认不加密，跨不可信网络时使用 HTTPS 反向代理或加密组网，不要只依赖 token。

## 首次配置

### 1. 创建 ComfyUI 管线

`examples/comfyui-txt2img.pipeline.json` 是完整创建请求。workflow 必须是 ComfyUI 页面导出的 **API Format**，不是普通界面导出的 JSON。

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/pipelines' `
  -H 'Authorization: Bearer 你的token' `
  -H 'Content-Type: application/json' `
  --data-binary '@examples/comfyui-txt2img.pipeline.json'
```

模板规则：

- 字符串精确等于 `"{{seed}}"`：用 input 中同名值替换，并保留数字、布尔、对象等 JSON 类型。
- `"prefix {{prompt}}"`：执行文本插值，只接受字符串、数字或布尔值。
- 缺少参数会在提交远端前失败。
- 大整数通过 `json.Number` 处理，不会先转为 float64，适用于 ComfyUI 64 位 seed。
- 管线的 `name`、`kind`、`provider` 创建后不可修改；需要变更时新建管线。

### 2. 注册节点

先创建管线，再注册节点。以下示例把同一台电脑上的 ComfyUI 与 YuE2 都标记为 `gpu-pc-01`：

```json
{
  "name": "GPU PC 01 / ComfyUI",
  "provider": "comfyui",
  "baseUrl": "http://192.168.1.11:8188",
  "hostId": "gpu-pc-01",
  "pipelines": ["character-image"],
  "enabled": true
}
```

```powershell
$headers = @{ Authorization = 'Bearer 你的token' }
$body = @{
  name = 'GPU PC 01 / ComfyUI'
  provider = 'comfyui'
  baseUrl = 'http://192.168.1.11:8188'
  hostId = 'gpu-pc-01'
  pipelines = @('character-image')
  enabled = $true
} | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri 'http://127.0.0.1:8080/api/v1/nodes' -Headers $headers -ContentType 'application/json' -Body $body
```

`hostId` 是物理主机身份，不是 IP 或端口。不要猜：同一电脑上的所有 GPU 重任务服务必须共用同一个值，不同电脑必须使用不同值。

节点由 Controller 每 10 秒检查一次。ComfyUI 检查 `GET /system_stats`。注册服务应由 Controller 独占；其他脚本直接操作同一实例会绕过中心主机锁，实例级 `/interrupt` 也可能影响外部任务。

### 3. 提交任务

修改 `examples/comfyui-txt2img.job.json` 中的 checkpoint 和参数，然后执行：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/jobs' `
  -H 'Authorization: Bearer 你的token' `
  -H 'Idempotency-Key: dsh-project-a-0001' `
  -H 'Content-Type: application/json' `
  --data-binary '@examples/comfyui-txt2img.job.json'
```

新任务返回 HTTP `202`。使用相同幂等键和相同语义 JSON 重试返回原任务及 HTTP `200`，不会重复生成。对象键顺序和空白不影响幂等比较；同一键对应不同参数返回 `409`。

```powershell
curl.exe 'http://127.0.0.1:8080/api/v1/jobs/job_xxx' -H 'Authorization: Bearer 你的token'
```

任务成功后，响应的 `artifacts[]` 包含鉴权下载地址。文件已经集中保存到 Controller，原 ComfyUI 节点随后下线也不影响下载。

## HTTP API

除 `GET /api/v1/health` 外，均需 `Authorization: Bearer <token>`，也支持 `X-API-Key`。

| 方法与路径 | 用途 |
|---|---|
| `GET /api/v1/summary` | 节点、主机和任务统计 |
| `GET /api/v1/nodes` | 节点列表 |
| `POST /api/v1/nodes` | 注册节点 |
| `PUT /api/v1/nodes/{id}` | 修改节点；运行中或主机锁定时拒绝 |
| `DELETE /api/v1/nodes/{id}` | 删除节点；运行中或主机锁定时拒绝 |
| `POST /api/v1/nodes/{id}/check` | 立即健康检查并返回最新节点 |
| `POST /api/v1/hosts/{hostId}/unblock` | 实际确认该物理机所有生成服务空闲后解锁 |
| `GET /api/v1/pipelines` | 管线列表 |
| `POST /api/v1/pipelines` | 创建管线 |
| `PUT /api/v1/pipelines/{name}` | 更新描述和 config；body 可省略 name |
| `DELETE /api/v1/pipelines/{name}` | 删除未被节点或历史任务引用的管线 |
| `POST /api/v1/jobs` | 创建任务，必须携带 `Idempotency-Key` |
| `GET /api/v1/jobs?status=queued&limit=100` | 查询任务，limit 为 1-500 |
| `GET /api/v1/jobs/{id}` | 任务详情及产物 |
| `POST /api/v1/jobs/{id}/cancel` | 取消排队或运行任务 |
| `GET /api/v1/artifacts/{id}/content` | 下载产物，支持 Range |

错误格式：

```json
{
  "error": {
    "code": "validation",
    "message": "具体原因"
  }
}
```

## 任务与锁状态

任务状态为 `queued`、`running`、`succeeded`、`failed`、`cancelled`。

- 调度按提交时间先进先出，在支持该管线且空闲的节点中选择最久未分配者。
- SQLite 唯一索引与认领条件同时限制同一 `hostId` 只有一个运行任务。
- `maxAttempts` 为 1-5，默认 1。只有连接被拒绝等“确定未接受远端工作”的错误会重试；模板错误、HTTP 拒绝、响应丢失和超时不会盲目重试。
- 运行任务默认 30 分钟超时。超时或错误时，Provider 会尝试取消并确认远端离开队列。
- 提交响应丢失、远端取消失败等不确定状态会写入持久化 `host_blocks`，任务终结但主机继续拒绝派单。
- 取消未确认返回 HTTP `409 cancel_unconfirmed`。这不是继续派单的信号；检查实际机器后再解锁。
- 解锁后节点回到 `unknown`，等待下一次健康检查，不会立即假定在线。

ComfyUI 取消会先检查 `/queue`：仅删除目标 pending prompt；只有目标处于 running 时才调用实例级 `/interrupt`。Submit 与 Cancel 在同一实例上互斥，避免中心自身的新任务被旧取消操作误伤。

## 恢复与产物

- 已保存 `remoteJobId` 的运行任务在 Controller 重启后继续轮询。
- 已提交但编号未知的运行任务会失败并锁定主机，避免重复生成。
- 产物按 job ID 和完整远端引用生成确定性 ID；恢复时复用已下载文件，不重复入库。
- 单个产物上限 512 MiB，单任务最多 64 个产物。
- 运行中的节点配置不能修改；健康探测回写会核对旧地址，过期结果会被丢弃。

## YuE2 接入

统一 `provider.Provider` 已定义 `Check`、`Submit`、`Wait`、`Download`、`Cancel`。当前 YuE2 实现会返回“适配信息尚未配置”，节点保持离线，任务不会误派发。

完成实际接入需要：

1. 提交方法、路径和请求 JSON/表单格式。
2. 任务 ID 字段及进度查询方式。
3. 成功、失败、输出文件的响应示例。
4. 取消接口及确认语义。
5. 可选鉴权方式。

## 测试

```powershell
go test ./...
go test -race ./...
```

Windows 下 `-race` 需要启用 CGO 并安装 C 编译器（例如 GCC/MinGW）；纯 Go SQLite 驱动本身不需要 CGO，正常构建和测试不受影响。

测试包含同机串行、多机并行、重复恢复、提交不确定隔离、取消失败隔离、ComfyUI 协议、历史错误、模板大整数、API 幂等和节点更新竞态。
