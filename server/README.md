# Mahoujin Server

Go 实现的中心调度器。生成资源由各机器的 `mahoujin-client` 配置并上报，server 只负责调度、调用 client、保存产物。普通提交客户端只需 HTTP，不需要安装本项目组件。

## 运行配置

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `MAHOUJIN_ADDR` | `127.0.0.1:8080` | HTTP 监听地址；非回环地址必须配置 token |
| `MAHOUJIN_API_TOKEN` | 空 | 管理 API Bearer token；空值仅允许回环监听 |
| `MAHOUJIN_CLIENT_TOKEN` | 空 | client 心跳与 agent 访问专用 token；空值关闭心跳接口，调度器不会获得资源 |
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
./mahoujin.exe --host 0.0.0.0 --port 8080 --token '替换为管理 token' --client-token '替换为节点 token'
```

命令行中的 token 可能留在终端历史或被进程查看工具看到，共享机器上建议改用 `MAHOUJIN_API_TOKEN`。HTTP 默认不加密，跨不可信网络时使用 HTTPS 反向代理或加密组网，不要只依赖 token。

`client token` 同时用于心跳和 server 调用 client agent，必须与每台 `mahoujin-client` 的 `token` 一致。所有 client 共用一个 token；需要区分权限时部署在多套独立实例中。

## 资源模型

节点（生成资源）不再由 server 手工注册：

1. 每台机器的 `mahoujin-client` 在配置文件中声明 `resources`。
2. client 每次心跳把完整资源列表连同 `agentUrl` 上报给 server。
3. server 用 `clientId + resourceId` 派生稳定节点 ID，节点 `baseUrl` 指向 client 的 agent 转发地址。
4. 健康检查、workflow 发现、提交、轮询、取消、产物下载都由 server 通过 agent 调用资源完成。
5. 资源从心跳中消失时立即移除；client 超过 30 秒无心跳时移除其全部资源。仍有运行中任务的资源先停用并标记离线，任务结束后清理。

旧版本通过 `POST /api/v1/nodes` 手工注册的节点会在启动迁移时停用；没有运行中任务的直接删除。该 API 已移除。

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

### 2. 在目标机器配置 client 资源

把 `mahoujin-client` 和一份 `mahoujin-client.json` 复制到生成机器。完整字段见 [client/README.md](../client/README.md)，最小示例：

```json
{
  "serverUrl": "http://192.168.0.10:8080",
  "clientId": "gpu-pc-01",
  "hostId": "gpu-pc-01",
  "token": "节点 token",
  "listen": "0.0.0.0:9100",
  "advertiseUrl": "http://192.168.1.11:9100",
  "resources": [
    {
      "id": "comfyui-main",
      "name": "GPU PC 01 / ComfyUI",
      "provider": "comfyui",
      "baseUrl": "http://127.0.0.1:8188",
      "pipelines": ["character-image"],
      "enabled": true
    }
  ]
}
```

```powershell
./mahoujin-client.exe --config ./mahoujin-client.json
```

`hostId` 是物理主机身份，不是 IP 或端口。同一电脑上的所有 GPU 重任务服务必须共用同一个 `hostId`，不同电脑必须使用不同值。`pipelines` 必须引用 server 上已创建、且 provider 匹配的管线；未声明的资源不会被分配任务，server 会在心跳响应里返回 warning，client 记录到日志。

`agentUrl` 必须能被 server 访问。client 默认监听 `0.0.0.0:9100`，留空 `advertiseUrl` 时会根据 `listen` 与 server 地址推断本机出口 IP；跨网段或 NAT 环境请显式填写。防火墙需要放行该端口。

### 3. 确认资源上线

```powershell
curl.exe 'http://127.0.0.1:8080/api/v1/nodes' -H 'Authorization: Bearer 你的token'
```

client 启动后资源最多一个探测周期（10 秒）内变为 `online`。`localUrl` 是 client 本机地址，`agentUrl` 是 server 转发地址；`lastHeartbeatAt` 用于判断上报是否新鲜。停止 client 后资源会自动消失，无需手工删除。

### 4. 发现模型并同步 workflow（可选）

对 ComfyUI 资源触发发现：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/nodes/node_xxx/discover' `
  -H 'Authorization: Bearer 你的token'
```

该操作通过 agent 访问 ComfyUI 的 `/object_info`，并读取 `workflows/` 中保存的 JSON workflow。响应包含：

- `models`：按 `kind` 分类的模型名称，以及对应的 `nodeTypes`、`inputNames`，便于确定 checkpoint、LoRA、VAE 等参数值。
- `workflows`：远端路径、格式、是否可执行、导入状态和对应的 Mahoujin 管线名称。
- `imported`、`updated`、`existing`：本次新建、更新和未变化的管线数量。
- `warnings`：旧版 ComfyUI 没有 workflow 管理接口、个别文件读取失败，以及“管线已导入但资源未声明”等非致命问题。

只有 **API Format** workflow 会自动导入。页面保存的 UI Format 会标记为 `unsupported`，需要在 ComfyUI 页面通过“导出 API Format”获得可执行 JSON。导入配置记录来源节点和路径；再次发现会更新同一来源的管线，不覆盖手工管线，也不会因远端文件消失而删除管线。

发现不会自动修改资源的管线声明。导入成功后，把返回的管线名加入 client 配置的 `resources[].pipelines`，下一次心跳后即可调度。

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

任务成功后，响应的 `artifacts[]` 包含鉴权下载地址。文件已经集中保存到 Server，原 ComfyUI 资源离线也不影响下载。

## HTTP API

除 `GET /api/v1/health` 外，均需 `Authorization: Bearer <token>`，也支持 `X-API-Key`。client 心跳与 agent 转发使用独立的 `client-token`。

| 方法与路径 | 用途 |
|---|---|
| `GET /api/v1/summary` | 节点、主机和任务统计 |
| `GET /api/v1/nodes` | 资源列表 |
| `POST /api/v1/nodes/{id}/check` | 立即通过 client agent 健康检查并返回最新资源 |
| `POST /api/v1/nodes/{id}/discover` | 通过 client agent 发现 ComfyUI 模型、硬件与 workflow，导入可执行管线 |
| `GET /api/v1/nodes/{id}/monitor` | 获取该 hostId 最近一次 client GPU 监控快照 |
| `POST /api/v1/client/heartbeat` | client 上报 GPU 与资源，仅接受 client token |
| `POST /api/v1/hosts/{hostId}/unblock` | 实际确认该物理机所有生成服务空闲后解锁 |
| `GET /api/v1/pipelines` | 管线列表 |
| `POST /api/v1/pipelines` | 创建管线 |
| `PUT /api/v1/pipelines/{name}` | 更新描述和 config；body 可省略 name |
| `DELETE /api/v1/pipelines/{name}` | 删除未被资源或历史任务引用的管线 |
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

- 调度按提交时间先进先出，在支持该管线且空闲的资源中选择最久未分配者。
- SQLite 唯一索引与认领条件同时限制同一 `hostId` 只有一个运行任务。
- `maxAttempts` 为 1-5，默认 1。只有连接被拒绝等“确定未接受远端工作”的错误会重试；模板错误、HTTP 拒绝、响应丢失和超时不会盲目重试。
- 运行任务默认 30 分钟超时。超时或错误时，Provider 会尝试取消并确认远端离开队列。
- 提交响应丢失、远端取消失败等不确定状态会写入持久化 `host_blocks`，任务终结但主机继续拒绝派单。
- 取消未确认返回 HTTP `409 cancel_unconfirmed`。这不是继续派单的信号；检查实际机器后再解锁。
- 解锁后资源回到 `unknown`，等待下一次健康检查，不会立即假定在线。
- client 失联且资源有运行中任务时，资源被停用；任务继续等待到成功、失败或超时，不会因资源消失被自动重试。

ComfyUI 取消会先检查 `/queue`：仅删除目标 pending prompt；只有目标处于 running 时才调用实例级 `/interrupt`。Submit 与 Cancel 在同一实例上互斥，避免中心自身的新任务被旧取消操作误伤。这些请求都经过 client agent。

## 恢复与产物

- 已保存 `remoteJobId` 的运行任务在 Server 重启后继续轮询。
- 已提交但编号未知的运行任务会失败并锁定主机，避免重复生成。
- 产物按 job ID 和完整远端引用生成确定性 ID；恢复时复用已下载文件，不重复入库。
- 单个产物上限 512 MiB，单任务最多 64 个产物。
- 运行中的资源不会被心跳更新删除或改写路由；健康探测回写会核对旧地址，过期结果会被丢弃。

## 旧版数据迁移

启动时：

- 旧版手工节点（没有 `clientId`）被置为停用；没有运行中任务的直接删除。仍有运行中任务的节点保留到下次重启。
- 原有管线、任务、产物、主机锁保持不变。

## YuE2 接入

统一 `provider.Provider` 已定义 `Check`、`Submit`、`Wait`、`Download`、`Cancel`。当前 YuE2 实现会返回“适配信息尚未配置”，资源保持离线，任务不会误派发。YuE2 资源现在同样由 client 配置并上报，只需在 server 实现 adapter，经同一个 agent 转发访问即可。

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

测试包含同机串行、多机并行、重复恢复、提交不确定隔离、取消失败隔离、ComfyUI 协议、历史错误、模板大整数、API 幂等、心跳资源注册/移除、client 失联清理，以及经 client agent 的任务全链路（含鉴权与产物回传）。
