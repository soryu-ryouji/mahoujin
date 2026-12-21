# Mahoujin Client

Client 持有上游地址、凭据、驱动和权限。每次心跳向 Server 发布资源、管线和类型，并接收固定的执行操作。可以只运行云端网关资源，无需本地 GPU。配置和心跳是两种独立的数据结构。

## 独立构建与测试

```powershell
cd client
go test ./...
go build -trimpath -o mahoujin-client.exe ./cmd/mahoujin-client
go build -trimpath -o updater.exe ./cmd/updater
```

Linux / macOS 将输出名称改为 `mahoujin-client`。项目有独立 `go.mod`，构建和测试都需要保留同级的 `contracts/` 和 `logging/`。

## 自动更新

`mahoujin-client --version` 打印当前版本。`update_public_key` 未配置时关闭自动更新。启用时把 `updater` 放在同一可写目录。`--once` 不触发更新。[密钥生成、发布与回滚](../docs/client-updates.md)。

## 配置

运行子命令生成配置到指定路径，然后按实际环境修改 `server_url`、`token` 和资源地址：

```powershell
.\mahoujin-client.exe init-config .\mahoujin-client.toml
```

传目录时会在目录下创建 `mahoujin-client.toml`；文件已存在时拒绝覆盖，确认覆盖加 `--force`。也可以直接用 `--config` 或 `MAHOUJIN_CLIENT_CONFIG` 指定路径启动：

```powershell
.\mahoujin-client.exe --config .\mahoujin-client.toml
```

配置文件只在启动时读取一次，`resources` 是资源的唯一来源；改完配置后重启 client 生效，不需要每次启动重复传参数。启动日志会逐条打印已声明的资源、provider、管线与自动发现开关，便于确认配置被读到。

最小可用配置只有三项：

```toml
server_url = "http://192.168.0.10:8080"
token = "server 的 client token"

[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
```

必填字段：

| 字段 | 说明 |
|---|---|
| `server_url` | Server HTTP(S) 根地址 |
| `token` | server 的 client token，心跳与 worker 共用；必须与 server 的 `--client-token` 一致 |
| `[[resources]]` | 本机生成资源列表，见下 |

可省略字段：

| 字段 | 默认值 / 说明 |
|---|---|
| `client_id` | 主机名。本次 client 进程的唯一标识；改变它会生成新的资源节点 |
| `host_id` | 主机名。物理主机身份；同一台机器上的多个 client 必须共用同一个值，互斥调度按它生效 |
| `listen` | `0.0.0.0:9100`，worker 监听地址 |
| `advertise_url` | 留空时按 `listen` 和 server 地址推断；NAT、跨网段或多网卡导致推断不对时再显式填写 |
| `nvidia_smi` | 从 PATH 查找 `nvidia-smi` |
| `interval` | `5s`，范围 2s-10s |

### 部署拓扑：一台机器一个 client

推荐每台机器只运行一个 `mahoujin-client`。一个 client 可以在 `resources` 里声明多个生成服务，例如两个不同端口的 ComfyUI；它们共用同一个 worker 端口、同一个 `host_id` 和同一份 GPU 心跳。

不要为了“多跑几个任务”在**同一台机器**上起多个 client：调度器按 `host_id` 串行 GPU 重任务，多个 client 只会重复上报资源、争抢同一块 GPU，不会增加并行度。需要多机并行时，用多台机器，而不是单机多 client。

只有确实需要独立进程生命周期、不同系统账号或独立重启粒度时，才在同一台机器上起多个 client。这时：

- 每个 client 用**不同的 `client_id`**，否则会互相覆盖节点和监控。
- 所有 client 必须写**相同的 `host_id`**，否则会被当成多台机器，GPU 任务可能并发。
- 每个 client 用不同的 `listen` 端口，并确保 Server 能访问各自的 `advertise_url`。

### client_id 和 host_id 的区别

- `client_id` 标识“这个 client 进程/配置”，用于派生资源节点 ID。client 重启后 `client_id` 不变，节点身份就不变。
- `host_id` 标识“这台物理主机”，用于 GPU 重任务互斥。同一台电脑上的多个 client（例如两个不同端口的 ComfyUI）必须写同一个 `host_id`，否则 server 会认为它们是两台机器，可能同时派发两个 GPU 重任务。
- 大多数机器只跑一个 client，这时两者可以都省略，默认都是主机名；也可以都写成同一个值，例如 `gpu-pc-01`。
- 显式设置 `client_id` 但省略 `host_id` 时，`host_id` 仍然是主机名；功能上没问题，只是两个值看起来不一样。只有“同一台机器跑多个 client”时才必须显式设置 `host_id`。

### server_url、listen、advertise_url 不是重复参数

- `server_url`：client 主动连接 Server 的地址（出站）。
- `listen`：client 在本机监听的 worker 端口，供 Server 反向访问资源。
- `advertise_url`：Server 实际用来访问这个 worker 的地址。留空时 client 会通过 UDP 连接 Server 推断本机出口 IP；跨网段、NAT、多网卡或 Server 与 client 不在同一网络时，自动推断可能不对，需要显式写。
- 三者方向不同：`server_url` 是 client → server，`listen`/`advertise_url` 是 server → client。

资源字段：

| 字段 | 必填 | 说明 |
|---|---|---|
| `id` | 是 | 资源唯一标识，1-64 位字母、数字、点、下划线或连字符；server 用 `client_id + id` 派生节点 ID |
| `provider` | 是 | Client 已安装的驱动，内置 `comfyui` 和 `http-job` |
| `comfy_api_key_env` | 否 | 付费节点的本机密钥环境变量名，需指定管线文件和回环地址或 HTTPS，见[示例](../contracts/pipelines.md) |
| `base_url` | 是 | 资源在本机的地址，例如 `http://127.0.0.1:8188`，不能带查询串 |
| `sync` | 否 | [从 Server 安装 ComfyUI、插件及离线 Python 依赖、模型和管线](../docs/server-catalog.md)，可选[可信 Client 直传](../docs/lan-deployment.md)；默认关闭 |
| `start_command` | 否 | 启动本机服务的程序和参数数组，省略时只连接，不启动 |
| `start_dir` | 否 | 启动程序的工作目录，默认是 TOML 所在目录；仅与 `start_command` 一起使用 |
| `name` | 否 | 显示名称，省略时用 `id` |
| `pipeline_files` | 否 | 管线 JSON 文件列表，每个文件一条，路径相对于 TOML 文件，支持绝对路径 |
| `auto_pipelines` | 否 | 是否自动发现 ComfyUI 工作流 |
| `enabled` | 否 | 是否参与调度，默认 `true`。停用后 Client 拒绝调用 |
| `kinds` | 否 | 开放的产物类型，例如 `["audio"]`。省略时开放该驱动支持的类型，空数组或不支持的值会导致启动失败 |
| `capacity` | 否 | 默认为 1。HTTP Job 可设 1–128，ComfyUI 固定为 1 且同主机互斥 |
| `token_env` | 否 | HTTP Job 的 Bearer 密钥环境变量名。HTTPS 或回环 HTTP |
| `allow_file_upload` | 否 | 允许任务参考文件上传，当前两种驱动默认开启 |

多台机器部署相同的图像、3D 和音效管线时，可以复用 [ComfyUI 管线样例与模型校验清单](examples/comfyui/README.md)。各机单独配置地址、身份、凭据和启动命令。

### 随 Client 启动本机资源

如果 ComfyUI 需要手动启动，在已有的 `[[resources]]` 下加 `start_dir` 和 `start_command` 即可。例如，Windows 便携版直接调用自带的 Python，避免启动脚本里的 `pause`，也不自动打开浏览器：

```toml
[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
start_dir = 'D:\Tools\ComfyUI'
start_command = ['.\python_embeded\python.exe', '-s', 'ComfyUI\main.py', '--windows-standalone-build', '--disable-auto-launch', '--listen', '127.0.0.1', '--port', '8188']
```

Linux / macOS 的虚拟环境可以写 `start_dir = '/opt/ComfyUI'` 和 `start_command = ['./.venv/bin/python', 'main.py', '--port', '8188']`。本机 `http-job` 服务也可以指定自己的启动命令。

- 只允许回环地址（如 `localhost`、`127.0.0.1`、`[::1]`）。启动参数中的端口要和 `base_url` 一致，每个本机端口只能有一个启用的启动命令。
- `start_dir` 的相对路径按 TOML 目录解析。数组第一项是可执行文件：相对路径按 `start_dir` 解析，裸程序名从 `PATH` 查找。其余每项是一个参数，不自动经过 shell。请只使用可信的本机配置；Server 无法下发命令。子进程不继承 `MAHOUJIN_*` 变量，输出不并入 Client 日志。
- Client 启动时先检查服务（ComfyUI `/system_stats`，HTTP Job `/health`），只在连接被拒绝时启动一次。已有服务会复用；若端口已响应但健康检查失败，不再起第二个进程。`enabled = false` 和 `--once` 不启动服务。
- 等待就绪期间，心跳保留该资源但暂时停用调度和自动发现，不影响其他资源。通过检查后下一次心跳启用。命令无法执行或等待超过 2 分钟（配置 `plugin_pins` 时为 5 分钟）会告警，恢复常规健康检查。Client 不负责崩溃重启，退出或更新时也不会主动终止服务。

### 开放独立的音频服务

将 [http-job-voice.pipeline.json](../server/examples/http-job-voice.pipeline.json) 复制到 TOML 同目录，修改模型名和使用说明。在同一份配置中追加以下资源，设置环境变量 `STUDIO_TOKEN` 后重启 Client。`http-job` 需要指定管线文件，不支持自动发现。

```toml
[[resources]]
id = "studio"
provider = "http-job"
base_url = "https://studio.example.com/v1"
token_env = "STUDIO_TOKEN"
capacity = 3
kinds = ["audio"]
pipeline_files = ["http-job-voice.pipeline.json"]
```

每份[管线文件](../contracts/pipeline.v1.schema.json)必须填写 `name`、`provider`、`kind`、`description` 和 `config`。说明供 Agent 选择管线，建议写清用途、输入限制和输出格式。`inputSchema` 和 `outputs` 可进一步约束参数和产物。修改文件内容或 `name` 后重启 Client，移除时从 `pipeline_files` 去掉该文件。缺失或无效的文件会导致启动失败。

同名同内容可共享。内容或说明冲突会告警并排除冲突资源。所有发布者撤回旧名称后，Server 将其移出目录。停机只影响在线状态，永久退役前要用原 `clientId` 上报移除资源后的配置。

资源只在 client 配置中维护。心跳里的 `resources` 是完整集合：从配置里删掉一个资源，server 会在下一次心跳时移除对应节点；client 停止超过 30 秒，其全部资源也会被移除。正在执行任务的资源会先停用，任务结束后再清理。

### 工作流自动发现

ComfyUI 资源只需要写 `id`、`provider` 和 `base_url`，即可自动发现工作流。

```toml
[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
```

资源首次上线时 Client 读取 ComfyUI 的已保存 workflow，之后每 5 分钟同步一次。只有 **API Format** 且可执行的 workflow 会自动导入为管线并关联到该资源；UI Format 需要在 ComfyUI 页面重新导出。

默认规则：

- 省略 `pipeline_files` 时，ComfyUI 默认启用自动发现。
- 指定 `pipeline_files`（包括 `[]`）时默认关闭自动发现。显式设置 `auto_pipelines = true` 可同时启用两种来源。
- Client 根据相对路径命名，并附上工作流名称和必填参数。工作流改名或移除后，在下次完整扫描时同步。失败或不完整的扫描不会撤回缺失项。
- 需要自定义说明时可直接使用[管线文件示例](../server/examples/comfyui-txt2img.pipeline.json)，把导出的 API Format 工作流放进 `config.workflow`。

## 运行参数

配置文件是主要入口，命令行参数用于临时覆盖：

| 参数 | 对应环境变量 | 说明 |
|---|---|---|
| `--config` | `MAHOUJIN_CLIENT_CONFIG` | TOML 配置文件路径；显式指定时必须存在 |
| `--server` | `MAHOUJIN_SERVER_URL` | Server HTTP(S) 根地址 |
| `--client-id` | `MAHOUJIN_CLIENT_ID` | 客户端标识 |
| `--host-id` | `MAHOUJIN_CLIENT_HOST_ID` | 物理主机 `host_id` |
| `--token` | `MAHOUJIN_CLIENT_TOKEN` | client token |
| `--listen` | `MAHOUJIN_CLIENT_LISTEN` | worker 监听地址 |
| `--advertise-url` | `MAHOUJIN_CLIENT_ADVERTISE_URL` | server 访问 worker 的地址 |
| `--nvidia-smi` | `MAHOUJIN_NVIDIA_SMI` | `nvidia-smi` 路径 |
| `--interval` | 无 | 心跳间隔，2-10 秒 |
| `--once` | 无 | 只采集并上报一次，失败返回非零退出码 |

优先级：命令行 > 环境变量 > 配置文件 > 默认值。

## 日志

- 默认显示 Server 地址和资源声明。`debug` 额外显示主机 ID、监听端口、心跳间隔和执行接口调用。配置见[运行日志](../README.md#运行日志)。
- 任务接单、完成与取消记录使用 Server 分配的任务 ID。上游地址、请求体和凭据不作为日志字段。
- 心跳正常时每 5 分钟汇总一条，包含 GPU 利用率、显存、温度以及 CPU / 内存占用，不再每次心跳打印。
- 心跳失败只在首次、错误变化或持续失败每 5 分钟时提示；恢复后打印一条“心跳恢复”。
- GPU 采集错误在状态变化时提示。仅提供云端资源或监控时，GPU 采集失败记录在 `debug`。
- Server 返回的管线/资源 warning 只在内容变化时打印。

## 执行接口与网络

`workerUrl` 来自 `advertise_url`。Server 通过[固定操作](../contracts/README.md)调用 Client。Client 只接受带有效 token、绑定标识和已授权操作的请求。HTTP Job 与 ComfyUI 的上游地址、密钥及密钥环境变量名均不进入心跳。

Server 必须能访问 `workerUrl`，所以不要把 `listen` 绑在 `127.0.0.1` 上再让跨机器 server 调用；操作系统防火墙也要放行该端口。HTTP 默认不加密，跨不可信网络时请使用 HTTPS 反向代理或加密组网。

## 代码边界

- `cmd/mahoujin-client`：配置解析、进程生命周期、心跳循环、worker 监听。
- `internal/config`：配置文件校验与资源规范化。
- `internal/resource`：本机私有资源配置，不直接上报。
- `internal/peer`：局域网资源包索引、授权下载、校验和激活。
- `worker` 和 `provider` 负责鉴权、授权、驱动选择与执行。
- `internal/metrics`：本地 `nvidia-smi`、CPU 与内存采集（Windows / Linux），不包含 HTTP 逻辑。
- `internal/transport`：心跳 HTTP 传输。
- `internal/heartbeat`：client 自己的心跳 DTO，不导入 server 类型。
- `../contracts`：跨语言、跨项目的版本化协议与双方契约测试样例。

后续可以用其他语言或运行时完整替换此目录，只要继续遵守 `contracts/` 中的心跳 schema 与 执行协议。
