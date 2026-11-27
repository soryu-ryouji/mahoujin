# Mahoujin Client

目标机器上的客户端：声明本机可用的生成资源（ComfyUI、YuE2 等），定期向 server 上报 GPU 与资源，并提供一个带鉴权的资源反向代理，让 server 能访问这些本机服务。不依赖 `server` module。

## 独立构建与测试

```powershell
cd client
go test ./...
go build -trimpath -o mahoujin-client.exe ./cmd/mahoujin-client
```

Linux / macOS 将输出名称改为 `mahoujin-client`。项目有独立 `go.mod`，可以单独复制此目录构建；运行契约测试时需要同时保留仓库根目录的 `contracts/`。

## 配置

复制 [mahoujin-client.example.json](mahoujin-client.example.json) 为 `mahoujin-client.json`，放在程序目录或当前工作目录，然后直接启动：

```powershell
.\mahoujin-client.exe
```

也可以用 `--config` 或 `MAHOUJIN_CLIENT_CONFIG` 指定路径。配置文件字段：

| 字段 | 说明 |
|---|---|
| `serverUrl` | Server HTTP(S) 根地址 |
| `clientId` | 客户端唯一标识，默认主机名 |
| `hostId` | 物理主机身份；同一台机器上的所有资源共用它，互斥调度按它生效 |
| `token` | server 的 client token，心跳与 agent 共用 |
| `listen` | agent 监听地址，默认 `0.0.0.0:9100` |
| `advertiseUrl` | server 访问 agent 的地址；留空时按 `listen` 和 server 地址推断 |
| `nvidiaSmi` | `nvidia-smi` 路径，默认从 PATH 查找 |
| `interval` | 心跳间隔，默认 `5s`，范围 2s-10s |
| `resources` | 本机生成资源列表，见下 |

资源字段：

| 字段 | 说明 |
|---|---|
| `id` | 资源唯一标识，1-64 位字母、数字、点、下划线或连字符；server 用 `clientId + id` 派生节点 ID |
| `name` | 显示名称，省略时用 `id` |
| `provider` | `comfyui`、`yue2`，或 server 未来支持的 provider 名称 |
| `baseUrl` | 资源在本机的地址，例如 `http://127.0.0.1:8188`，不能带查询串 |
| `pipelines` | 该资源可执行的管线名称；必须是 server 上已创建的管线 |
| `enabled` | 是否参与调度，默认 `true` |

资源只在 client 配置中维护。心跳里的 `resources` 是完整集合：从配置里删掉一个资源，server 会在下一次心跳时移除对应节点；client 停止超过 30 秒，其全部资源也会被移除。正在执行任务的资源会先停用，任务结束后再清理。

## 运行参数

配置文件是主要入口，命令行参数用于临时覆盖：

| 参数 | 对应环境变量 | 说明 |
|---|---|---|
| `--config` | `MAHOUJIN_CLIENT_CONFIG` | 配置文件路径；显式指定时必须存在 |
| `--server` | `MAHOUJIN_SERVER_URL` | Server HTTP(S) 根地址 |
| `--client-id` | `MAHOUJIN_CLIENT_ID` | 客户端标识 |
| `--host-id` | `MAHOUJIN_CLIENT_HOST_ID` | 物理主机 `hostId` |
| `--token` | `MAHOUJIN_CLIENT_TOKEN` | client token |
| `--listen` | `MAHOUJIN_CLIENT_LISTEN` | agent 监听地址 |
| `--advertise-url` | `MAHOUJIN_CLIENT_ADVERTISE_URL` | server 访问 agent 的地址 |
| `--nvidia-smi` | `MAHOUJIN_NVIDIA_SMI` | `nvidia-smi` 路径 |
| `--interval` | 无 | 心跳间隔，2-10 秒 |
| `--once` | 无 | 只采集并上报一次，失败返回非零退出码 |

优先级：命令行 > 环境变量 > 配置文件 > 默认值。

## Agent 与网络

配置了 `resources` 时，client 会监听 `--listen` 并在心跳中上报 `agentUrl`：

```text
http://<advertiseUrl>/agent/v1/resources/<resourceId>/<资源原始路径>
```

- server 使用 `Authorization: Bearer <client-token>` 访问，其他请求一律 401。
- 只能访问配置中声明的资源；token 不会转发给 ComfyUI 等下游服务。
- 方法、路径、查询串、请求体、状态码和流式响应都会保留，因此产物下载和取消请求仍按原协议工作。
- 未配置 `resources` 时只上报 GPU 监控，不监听端口，行为与旧版监控客户端一致。

Server 必须能访问 `agentUrl`，所以不要把 `listen` 绑在 `127.0.0.1` 上再让跨机器 server 调用；操作系统防火墙也要放行该端口。HTTP 默认不加密，跨不可信网络时请使用 HTTPS 反向代理或加密组网。

## 代码边界

- `cmd/mahoujin-client`：配置解析、进程生命周期、心跳循环、agent 监听。
- `internal/config`：配置文件校验与资源规范化。
- `internal/resource`：资源 DTO，与心跳契约字段一致。
- `internal/agent`：带鉴权的资源反向代理。
- `internal/metrics`：本地 `nvidia-smi` 采集，不包含 HTTP 逻辑。
- `internal/transport`：心跳 HTTP 传输。
- `internal/heartbeat`：client 自己的心跳 DTO，不导入 server 类型。
- `../contracts`：跨语言、跨项目的版本化协议与双方契约测试样例。

后续可以用其他语言或运行时完整替换此目录，只要继续遵守 `contracts/` 中的心跳 schema 与 agent 转发协议。
