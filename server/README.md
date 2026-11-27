# Mahoujin Server

Go 实现的中心调度器。客户端只依赖 HTTP，不需要在 DSH 或生成电脑上安装本项目组件。

## 运行配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `MAHOUJIN_ADDR` | `127.0.0.1:8080` | HTTP 监听地址；非回环地址必须配置 token |
| `MAHOUJIN_API_TOKEN` | 空 | 管理 API Bearer token；空值仅允许回环监听 |
| `MAHOUJIN_CLIENT_TOKEN` | 空 | client 心跳专用 token；空值关闭心跳接口，不能用于管理 API |
| `MAHOUJIN_DATA_DIR` | `./data` | SQLite、生成产物和主机锁数据目录 |
| `MAHOUJIN_DATABASE` | `<data>/mahoujin.db` | 可选的独立 SQLite 路径 |
| `MAHOUJIN_WEB_DIR` | 程序旁的 `web/` | 可选的 Vue `dist` 目录；未设置时自动加载包含 `index.html` 的程序旁 `web/`，没有则不托管前端 |

`--host` 和 `--port` 分别覆盖 `MAHOUJIN_ADDR` 中的主机和端口；未提供时沿用环境变量，默认是 `127.0.0.1:8080`。支持 IPv4、主机名和 IPv6，例如 `--host ::1 --port 8080`。`--token` 覆盖 `MAHOUJIN_API_TOKEN`，`--client-token` 覆盖 `MAHOUJIN_CLIENT_TOKEN`，未提供时沿用对应环境变量。

只运行一个 Server 实例。当前没有多 Server lease/fencing，不支持多个实例共享同一数据库。

```powershell
go build -o mahoujin.exe ./cmd/server
Push-Location ../client
go build -o mahoujin-client.exe ./cmd/mahoujin-client
Pop-Location

$env:MAHOUJIN_WEB_DIR = '../web/dist'
./mahoujin.exe --host 0.0.0.0 --port 8080 --token '替换为管理 token' --client-token '替换为不同的节点 token'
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

节点由 Server 每 10 秒检查一次。ComfyUI 检查 `GET /system_stats`。注册服务应由 Server 独占；其他脚本直接操作同一实例会绕过中心主机锁，实例级 `/interrupt` 也可能影响外部任务。

### 3. 发现模型并同步 workflow

节点注册后，其他 Agent 可以触发资源发现：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/nodes/node_xxx/discover' `
  -H 'Authorization: Bearer 你的token'
```

该操作通过 ComfyUI `/object_info` 获取模型，并读取 `workflows/` 中保存的 JSON workflow。响应包含：

- `models`：按 `kind` 分类的模型名称，以及对应的 `nodeTypes`、`inputNames`，便于确定 checkpoint、LoRA、VAE 等参数值。
- `workflows`：远端路径、格式、是否可执行、导入状态和对应的 Mahoujin 管线名称。
- `imported`、`updated`、`existing`：本次新建、更新和未变化的管线数量。
- `warnings`：旧版 ComfyUI 没有 workflow 管理接口、个别文件读取失败等非致命问题；模型发现结果仍会返回。

只有 **API Format** workflow 会自动导入。页面保存的 UI Format 会标记为 `unsupported`，需要在 ComfyUI 页面通过“导出 API Format”获得可执行 JSON。导入配置记录来源节点和路径；再次发现会更新同一来源的管线，不覆盖手工管线，也不会因远端文件消失而删除管线。成功导入或更新的管线会自动关联到该节点。

Agent 的完整发现流程：

1. `GET /api/v1/nodes` 获取节点 ID。
2. 对目标 ComfyUI 节点调用 `POST /api/v1/nodes/{id}/discover`。
3. 使用响应中的模型名称和 `pipeline`，或通过 `GET /api/v1/pipelines` 查看可调用模板。
4. 按下一节提交任务；没有占位符的导入 workflow 使用空对象 `"input": {}`。

### 4. 目标机器 GPU 监控

Server 配置 `--client-token` 或 `MAHOUJIN_CLIENT_TOKEN` 后，在目标机器运行：

```powershell
./mahoujin-client.exe --server http://192.168.0.10:8080 --host-id gpu-pc-01 --token '节点 token'
```

可用参数：

| 参数 | 对应环境变量 | 说明 |
|---|---|---|
| `--server` | `MAHOUJIN_SERVER_URL` | Server HTTP(S) 根地址，必填 |
| `--client-id` | `MAHOUJIN_CLIENT_ID` | 客户端标识，默认主机名 |
| `--host-id` | `MAHOUJIN_CLIENT_HOST_ID` | 必须与节点 `hostId` 一致，默认主机名 |
| `--token` | `MAHOUJIN_CLIENT_TOKEN` | client 专用 token，必填 |
| `--nvidia-smi` | `MAHOUJIN_NVIDIA_SMI` | `nvidia-smi` 路径，默认从 PATH 查找 |
| `--interval` | 无 | 心跳间隔，默认 5 秒，允许 2-10 秒 |
| `--once` | 无 | 只采集并上报一次，失败返回非零退出码 |

client 通过 `POST /api/v1/client/heartbeat` 主动上报 NVIDIA 核心利用率、整卡显存和温度，目标机器不需要开放额外端口。监控快照仅保存在 Server 内存中，重启后等待新心跳；超过 15 秒未更新会标记 `stale=true`。管理面板通过 `GET /api/v1/nodes/{id}/monitor` 获取快照。

该 token 只能调用 client 心跳接口，不能读取节点、管线或提交任务。任务执行链路仍直接使用节点 `baseUrl`，client 不代理 prompt。

### 5. 提交任务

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

任务成功后，响应的 `artifacts[]` 包含鉴权下载地址。文件已经集中保存到 Server，原 ComfyUI 节点随后下线也不影响下载。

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
| `POST /api/v1/nodes/{id}/discover` | 发现 ComfyUI 模型、硬件与 workflow，同步可执行管线并关联节点 |
| `GET /api/v1/nodes/{id}/monitor` | 获取该 hostId 最近一次 client GPU 监控快照 |
| `POST /api/v1/client/heartbeat` | client 上报心跳，仅接受 client token |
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

- 已保存 `remoteJobId` 的运行任务在 Server 重启后继续轮询。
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
