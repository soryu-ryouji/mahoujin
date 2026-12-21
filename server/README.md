# Mahoujin Server

Go 实现的中心调度器。生成资源由各机器的 `mahoujin-client` 配置并上报，Server 负责调度、调用 Client、保存产物和分发已签名的 Client 更新。普通提交客户端只需 HTTP，不需要安装本项目组件。

## 运行配置

最简单的方式是使用 TOML 配置文件。运行子命令生成到指定路径：

```powershell
./mahoujin.exe init-config ./mahoujin.toml
```

生成内容：

```toml
host = "127.0.0.1"
port = 8080
token = "替换为管理 token"
client_token = "替换为节点 token"
data_dir = "./data"
```

```powershell
./mahoujin.exe --config ./mahoujin.toml
```

配置文件就叫 `mahoujin.toml` 且位于当前目录或程序目录时，可以省略 `--config`。优先级：**命令行 > 环境变量 > 配置文件 > 默认值**。配置文件里的地址和 token 已经够用时，不需要再传 `--host`、`--port`、`--token`、`--client-token`。`data_dir`、`database`、`web_dir` 的相对路径按配置文件所在目录解析；用环境变量覆盖时按当前工作目录解析。

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `MAHOUJIN_CONFIG` | 当前目录或程序目录的 `mahoujin.toml` | TOML 配置文件路径 |
| `MAHOUJIN_ADDR` | `127.0.0.1:8080` | HTTP 监听地址；非回环地址必须配置 token |
| `MAHOUJIN_API_TOKEN` | 空 | 管理 API Bearer token；空值仅允许回环监听 |
| `MAHOUJIN_CLIENT_TOKEN` | 空 | client 心跳与执行接口访问专用 token；空值关闭心跳接口，调度器不会获得资源 |
| `MAHOUJIN_DATA_DIR` | `./data` | SQLite、生成产物和主机锁数据目录 |
| `MAHOUJIN_DATABASE` | `<data>/mahoujin.db` | 可选的独立 SQLite 路径 |
| `MAHOUJIN_WEB_DIR` | 程序旁的 `web/` | 可选的 Vue `dist` 目录；未设置时自动加载包含 `index.html` 的程序旁 `web/`，没有则不托管前端 |

`--host` 和 `--port` 分别覆盖配置文件和 `MAHOUJIN_ADDR` 中的主机和端口；优先级是 命令行 > 环境变量 > 配置文件 > 默认值。未提供时默认 `127.0.0.1:8080`，支持 IPv4、主机名和 IPv6，例如 `--host ::1 --port 8080`。`--token` 覆盖 `MAHOUJIN_API_TOKEN` 和配置文件的 `token`，`--client-token` 同理。

只运行一个 Server 实例。当前没有多 Server lease/fencing，不支持多个实例共享同一数据库。

```powershell
go build -o mahoujin.exe ./cmd/server
Push-Location ../client
go build -o mahoujin-client.exe ./cmd/mahoujin-client
Pop-Location

$env:MAHOUJIN_WEB_DIR = '../web/dist'
./mahoujin.exe --config ./mahoujin.toml
```

开发构建时 `web/dist` 在 `server/` 的上一级，所以用环境变量指一下；发布产物里 `web/` 在程序旁边，会自动加载。命令行中的 token 可能留在终端历史或被进程查看工具看到，共享机器上建议改用 `MAHOUJIN_API_TOKEN`。HTTP 默认不加密，跨不可信网络时使用 HTTPS 反向代理或加密组网，不要只依赖 token。

`client token` 同时用于心跳和 server 调用 Client 执行接口，必须与每台 `mahoujin-client` 的 `token` 一致。所有 client 共用一个 token；需要区分权限时部署在多套独立实例中。

## 局域网部署

在 Server TOML 顶层配置 `catalog_file = 'comfyui/server-catalog.toml'`，按[中心目录与首次部署](../docs/server-catalog.md)填写 GitHub、Hugging Face、PyPI wheel 文件链接和相对安装路径。插件和 Python 依赖还需目标本机的 `plugin_pins` 授权。启用后 Server 预先下载并校验所列文件，保存在 `<data_dir>/catalog/sha256/`，由管理员在 Web 选择在线 Client 并分配资源包。目录仅用 `depends_on` 声明包之间的依赖，不配置机器；Client 通过心跳获取包含全部依赖的计划。首台 Client 无需其他源，后续可用 Client 副本加速。不开启目录时仍可使用[独立直传](../docs/lan-deployment.md)。

## Client 版本

Server 在心跳时读取 `data_dir/client-updates/<系统>-<架构>/latest.json`。无需重启 Server。版本与升级状态可在“客户端”页查看。发布流程见[自动更新说明](../docs/client-updates.md)。

## 资源模型

节点（生成资源）不再由 server 手工注册：

1. 每台机器的 `mahoujin-client` 在配置文件中声明 `resources`；ComfyUI 资源只需要 `id`、`provider` 和 `base_url`。
2. client 每次心跳把完整资源列表连同 `workerUrl`、`autoPipelines` 上报给 server。
3. server 用 `clientId + resourceId` 派生稳定节点 ID，节点 `baseUrl` 指向 Client 的固定执行接口。
4. Client 通过 `publications` 发布本地管线文件。启用自动发现的资源首次上线及之后每 5 分钟同步工作流，也可调用 `POST /api/v1/nodes/{id}/discover` 请求 Client 立即扫描。
5. 管线名称、说明和执行配置由 Client 提供。同名同内容共享，定义或说明冲突时保留已有版本并提示。心跳超过 15 秒未更新时对应资源停止接单，无在线资源的管线置灰。最后一个发布者主动撤回或改名时移除旧名，任务快照继续保留。
6. 健康检查、workflow 发现、提交、轮询、取消、产物下载都由 Client 驱动完成。
7. 资源从心跳中消失时立即移除；client 超过 30 秒无心跳时移除其全部资源。仍有运行中任务的资源先停用并标记离线，任务结束后清理。
8. Server 按 `clientId` 在内存中保留最近一次心跳快照。Web 的“客户端”页据此展示在线数、每个客户端的资源/管线数量和 GPU 占用；心跳过期后标记离线，停止超过 5 分钟的记录自动移除。没有声明资源的 client 也会显示。

## 首次配置

### 管线契约与远端资源池

见[接入协议](../contracts/pipelines.md)。支持后端发现、输入校验、任务版本快照、共享模板和 Client 上报的 `http-job` 资源。下文的工作流与 GPU 互斥规则针对 ComfyUI。

### 1. 在 Client 发布管线

在执行机的 TOML 同目录放置 [comfyui-txt2img.pipeline.json](examples/comfyui-txt2img.pipeline.json)，调整工作流和 `description` 后在资源中配置文件路径。

```toml
[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
pipeline_files = ["comfyui-txt2img.pipeline.json"]
```

也可省略 `pipeline_files`，由 Client 自动发现本地 API Format 工作流。两种方式同时使用时显式开启 `auto_pipelines = true`。文件发布的更改在重启 Client 后生效，详见 [Client 配置](../client/README.md)。

### 2. 读取目录

```powershell
curl.exe 'http://127.0.0.1:8080/api/v1/pipelines' -H 'Authorization: Bearer 你的token'
```

Agent 和网页通过这一次只读请求取得全部管线说明、输入输出契约、版本、资源与可用数量。读取目录不会触发扫描。Server 不接受管线编辑或工作流写入请求。具体执行配置仅用于执行和任务快照。

### 3. 确认客户端与资源上线

```powershell
curl.exe 'http://127.0.0.1:8080/api/v1/clients' -H 'Authorization: Bearer 你的token'
curl.exe 'http://127.0.0.1:8080/api/v1/nodes' -H 'Authorization: Bearer 你的token'
```

Web 控制台的“客户端”页按 `clientId` 显示在线数、资源数、管线数和 GPU 利用率/显存占用；即使一个资源都没声明，只要心跳正常也会出现在这里。`GET /api/v1/clients` 返回同样的数据。

client 启动后资源最多一个探测周期（10 秒）内变为 `online`。`workerUrl` 是 Client 的执行地址，上游私有地址留在 Client；`lastHeartbeatAt` 用于判断上报是否新鲜。停止 client 后资源会自动消失，无需手工删除。

`GET /api/v1/nodes` 中与自动发现相关的字段：

- `autoPipelines`：该资源是否启用 ComfyUI workflow 自动发现。
- `pipelines`：当前可调度的并集（文件发布 + 自动发现）。
- `manualPipelines`、`discoveredPipelines`：文件发布和自动发现的两部分。
- `publicationConflicts` 列出因同名冲突而未被接受的管线。
- `lastDiscoveryAttemptAt`、`lastDiscoveredAt`、`discoveryError`：最近一次发现尝试、最近一次成功和错误信息。

### 4. 发现模型并同步 workflow（自动或手动）

启用自动发现的 ComfyUI 资源会在首次心跳和之后每 5 分钟自动执行一次；也可以对单个资源手动触发：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/nodes/node_xxx/discover' `
  -H 'Authorization: Bearer 你的token'
```

ComfyUI 的发现操作Client 访问 `/object_info`，并读取 `workflows/` 中保存的 JSON workflow。响应包含：

- `models`：按 `kind` 分类的模型名称，以及对应的 `nodeTypes`、`inputNames`，便于确定 checkpoint、LoRA、VAE 等参数值。
- `workflows`：远端路径、格式、是否可执行、导入状态和对应的 Mahoujin 管线名称。
- `imported`、`updated`、`existing`：本次新建、更新和未变化的管线数量。
- `warnings` 包括同名内容冲突或个别文件无法读取等提示。

只有 API Format 工作流可执行。UI Format 会标记为 `unsupported`，需要在 ComfyUI 中重新导出。Client 按工作流相对路径命名，根据文件名和模板参数生成说明。完整扫描确认源文件消失时撤回该资源的发布。

### UI Format 转换预览

Server 不会在发现阶段自动把 UI Format 变成可调度管线，避免对复杂 workflow 误转换。需要转换时使用预览工具：

```powershell
cd server
go run ./cmd/workflow-convert `
  --input .\ui-workflow.json `
  --comfy-url http://127.0.0.1:8188 `
  --output .\api-workflow.json
```

- 工具读取 ComfyUI 的 `/object_info` 过滤前端专用字段，支持新版 UI 的 `widgets_values_named`、`Reroute` 和 `PrimitiveNode`；旧版 UI 缺少 `widgets_values_named` 时会报错，请直接导出 API Format。
- `mute`/`bypass` 节点会直接报错，不会生成可能错误的执行图。
- `--expected another-api.json` 可以和已有 API Format 文件逐字段对比，输出 `match` 或具体差异路径。
- 转换结果确认无误后，保存到 ComfyUI 的 `user/default/workflows/`，下次发现会作为 API Format 自动导入。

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

任务 input 支持可选的 `title`：用于 Dashboard 标题和产物下载文件名。ComfyUI 管线可将其作为普通模板变量使用。省略时产物沿用 Provider 的原始文件名。

## HTTP API

除 `GET /api/v1/health` 外，均需 `Authorization: Bearer <token>`，也支持 `X-API-Key`。client 心跳与 执行接口使用独立的 `client-token`。

| 方法与路径 | 用途 |
|---|---|
| `GET /api/v1/summary` | 客户端、节点、主机和任务统计 |
| `GET /api/v1/clients` | 客户端列表：在线状态、资源/管线数量、GPU 占用、资源明细 |
| `GET /api/v1/nodes` | 资源列表 |
| `POST /api/v1/nodes/{id}/check` | 立即通过 Client 执行接口 健康检查并返回最新资源 |
| `POST /api/v1/nodes/{id}/discover` | 立即通过 Client 执行接口 发现 ComfyUI 模型、硬件与 workflow，导入并关联可执行管线 |
| `GET /api/v1/nodes/{id}/monitor` | 获取该资源所属 clientId 最近一次 GPU 监控快照 |
| `GET /api/v1/client/updates/{platform}/{sha256}` | 下载对应平台当前发布的 Client，仅接受 Client token |
| `GET /api/v1/catalog` | 获取 Server 缓存的资源包、按管线摘要索引的用途说明 `pipelineDescriptions` 及未就绪原因 |
| `POST /api/v1/deployments` | 部署所选资源包，`source = "@server"` 使用中心目录，进度见 `GET /api/v1/clients` |
| `POST /api/v1/deployments/{id}/cancel` | 取消尚未开始激活的资源包部署 |
| `POST /api/v1/client/heartbeat` | client 上报 GPU 与资源，仅接受 client token；启用 autoPipelines 的资源会触发后台发现 |
| `POST /api/v1/hosts/{hostId}/unblock` | 实际确认该物理机所有生成服务空闲后解锁 |
| `GET /api/v1/pipelines` | 全部 Client 发布的只读管线目录，含说明、版本、输入输出契约与资源状态 |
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

ComfyUI 取消会先检查 `/queue`：仅删除目标 pending prompt；只有目标处于 running 时才调用实例级 `/interrupt`。Submit 与 Cancel 在同一实例上互斥，避免中心自身的新任务被旧取消操作误伤。这些请求都经过 Client 执行接口。

## 恢复与产物

- 已保存 `remoteJobId` 的正常运行任务在 Server 重启后继续轮询。
- ComfyUI 返回 `prompt_id` 和非空 `node_errors` 时，其他子图可能已入队。Server 一起保存编号和失败原因，尝试取消该任务，确认离队后才放行同机任务。清理中重启会继续取消，不会把部分产物当作成功结果；无法确认离队则锁定主机。
- 已提交但编号未知的运行任务会失败并锁定主机，避免重复生成。
- 产物按 job ID 和完整远端引用生成确定性 ID；恢复时复用已下载文件，不重复入库。
- 单个产物上限 512 MiB，单任务最多 64 个产物。
- 运行中的资源不会被心跳更新删除或改写路由；健康探测回写会核对旧地址，过期结果会被丢弃。

## 日志

默认记录 Client 连接和资源更新、健康状态变化、任务排队与分配、完成、重试、失败以及任务状态未确认时的主机锁或槽位保留。按任务 ID 对照 Client 的接单和完成记录。配置、输出示例与 JSON 字段见[运行日志](../README.md#运行日志)。

## 数据目录与协议

Server 默认在 `data_dir/mahoujin.db` 保存数据，可通过 `database` 指定路径。启动时自动创建缺少的表和索引，保留已有数据。接口定义见 [v1 协议](../contracts/README.md)。

## 测试

```powershell
go test ./...
go test -race ./...
```

Windows 下 `-race` 需要启用 CGO 并安装 C 编译器（例如 GCC/MinGW）；纯 Go SQLite 驱动本身不需要 CGO，正常构建和测试不受影响。

测试包含同机串行、多机并行、重复恢复、提交不确定隔离、取消失败隔离、ComfyUI 协议、历史错误、模板大整数、API 幂等、心跳资源注册/移除、client 失联清理、自动发现管线关联与心跳触发，以及经 Client 执行接口 的任务全链路（含鉴权与产物回传）。
