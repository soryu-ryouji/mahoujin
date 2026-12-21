# Mahoujin Client

Client 持有上游地址、凭据、驱动和权限。每次心跳向 Server 发布资源、管线和类型，并接收固定的执行操作。可以只运行云端网关资源，无需本地 GPU。配置和心跳是两种独立的数据结构。

## 独立构建与测试

```powershell
cd client
go test ./...
go build -trimpath -o mahoujin-client.exe ./cmd/mahoujin-client
```

Linux / macOS 将输出名称改为 `mahoujin-client`。项目有独立 `go.mod`，构建和测试都需要保留同级的 `contracts/` 和 `logging/`。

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
| `comfy_api_key_env` | 否 | 付费节点的本机密钥环境变量名，需手动管线和回环地址或 HTTPS，见[示例](../contracts/pipelines.md) |
| `base_url` | 是 | 资源在本机的地址，例如 `http://127.0.0.1:8188`，不能带查询串 |
| `name` | 否 | 显示名称，省略时用 `id` |
| `pipelines` | 否 | 手动声明的管线名称；省略时 ComfyUI 自动发现 workflow |
| `auto_pipelines` | 否 | 是否让 Server 自动注册管线；省略时的默认值见下 |
| `enabled` | 否 | 是否参与调度，默认 `true`。停用后 Client 拒绝调用 |
| `kinds` | 否 | 开放的产物类型，例如 `["audio"]`。省略时开放该驱动支持的类型，空数组或不支持的值会导致启动失败 |
| `capacity` | 否 | 默认为 1。HTTP Job 可设 1–128，ComfyUI 固定为 1 且同主机互斥 |
| `token_env` | 否 | HTTP Job 的 Bearer 密钥环境变量名。HTTPS 或回环 HTTP |
| `allow_file_upload` | 否 | 允许任务参考文件上传，当前两种驱动默认开启 |
| `allow_workflow_write` | 否 | 允许写入 ComfyUI workflow，默认关闭，使用付费密钥时不可开启 |

### 开放独立的音频服务

在同一份配置中追加以下资源。启动前在 Client 的环境中设置 `STUDIO_TOKEN`，重启 Client 后在 Server 创建 [voice-preview](../server/examples/http-job-voice.pipeline.json)。每个手动管线名都要先由 Client 声明。`http-job` 必须列出管线，且不支持自动发现。

```toml
[[resources]]
id = "studio"
provider = "http-job"
base_url = "https://studio.example.com/v1"
token_env = "STUDIO_TOKEN"
capacity = 3
kinds = ["audio"]
pipelines = ["voice-preview"]
```

`pipelines` 授权管线名称。手动管线的模型、参数和工作流内容由具备管理权限的 Server 维护，需要限制计费模型时在网关账户设置权限。自动发现的工作流会额外比对来源路径和图内容。

资源只在 client 配置中维护。心跳里的 `resources` 是完整集合：从配置里删掉一个资源，server 会在下一次心跳时移除对应节点；client 停止超过 30 秒，其全部资源也会被移除。正在执行任务的资源会先停用，任务结束后再清理。

### 工作流自动发现

ComfyUI 资源只需要写 `provider` 和 `base_url`，不用再手写 `pipelines`：

```toml
[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
```

资源首次上线时 Client 读取 ComfyUI 的已保存 workflow，之后每 5 分钟同步一次。只有 **API Format** 且可执行的 workflow 会自动导入为管线并关联到该资源；UI Format 需要在 ComfyUI 页面重新导出。

默认规则：

- `pipelines` 省略：`auto_pipelines` 默认 `true`。
- `pipelines = []`：视为手动模式，不自动导入。
- `pipelines` 非空：`auto_pipelines` 默认 `false`，保持手动模式。
- 显式 `auto_pipelines` 优先于以上默认值。

手动 `pipelines` 和自动发现的管线是并集；手动声明的始终参与调度。自动发现失败或缺省时，资源详情会显示最后发现时间和错误，不会影响手动管线。

自动发现的管线按资源来源关联：同一 ComfyUI workflow 在多台机器上会各自导入，名称冲突时带哈希后缀。需要多台机器共用一个自定义管线名并都能被调度时，在这些机器的配置里把同一个管线名写进 `pipelines` 即可。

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
- `internal/resource`：资源 DTO，与心跳契约字段一致。
- `worker` 和 `provider` 负责鉴权、授权、驱动选择与执行。
- `internal/metrics`：本地 `nvidia-smi`、CPU 与内存采集（Windows / Linux），不包含 HTTP 逻辑。
- `internal/transport`：心跳 HTTP 传输。
- `internal/heartbeat`：client 自己的心跳 DTO，不导入 server 类型。
- `../contracts`：跨语言、跨项目的版本化协议与双方契约测试样例。

后续可以用其他语言或运行时完整替换此目录，只要继续遵守 `contracts/` 中的心跳 schema 与 执行协议。
