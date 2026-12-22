# Mahoujin Client（执行端）

Server 通过心跳下发执行配置、管线和完整依赖。Client 按分配校验文件、安装依赖、运行任务并报告状态。工作流 JSON 和资源目录只放在 Server。

## 构建与启动

Client、updater 和发布清单的唯一版本来源是 [version.toml](version.toml)。新发版只递增该文件中的 `version`，在 `client/` 执行 `go run ./cmd/client-release -out <更新目录>`，无需修改脚本或传版本参数。详见[发版说明](../docs/client-updates.md)。

```bash
go test ./...
go build -o mahoujin-client ./cmd/mahoujin-client
./mahoujin-client init-config ./mahoujin-client.toml
./mahoujin-client --config ./mahoujin-client.toml
```

最小配置（也支持环境变量）：

```toml
server_url = 'http://192.168.1.10:8080'
token = '替换为 Server 的 client_token'
# client_id = 'gpu-a'
# host_id = 'workstation-a'
```

只需在配置中填写 Server 地址和 `client_token`，然后直接运行 `mahoujin-client --config mahoujin-client.toml`。无需同步密钥、目录公钥或更新公钥。无需 `[[resources]]`、管线目录、ComfyUI 地址或预选安装包。`--once` 只发送一次监控，不部署、不启动服务。

## 本机信任边界

[配置模板](mahoujin-client.example.toml) 中的 `[client]` 只限定本机可用目录和缓存权限。`root` 默认是 Client 配置所在目录，运行时、模型、插件和本机状态放在 `<client.root>/assets/comfyui/`。复用已有 ComfyUI 时，用 `comfyui_dir` 直接指定含 `models/` 的数据目录，不再追加路径。相对路径按 Client TOML 所在目录解析。不要把用户目录或整个磁盘作为 ComfyUI 数据目录。

```toml
[client]
root = '.'
# comfyui_dir = 'D:\Tools\ComfyUI\ComfyUI'  # 已有环境才设置
```

运行时、插件、wheel 和对应的摘要由中心统一维护。Client 仅在获分配便携包后使用内置启动器。已有外部环境若要安装 wheel，可指定本机 `plugin_python` 路径。[缓存加速](../docs/lan-deployment.md) 默认关闭。

## 接入与恢复

- 默认每 5 秒同步，允许 2–10 秒。`client_id` 绑定分配，必须稳定且唯一。`host_id` 绑定物理机 GPU 互斥，两者默认主机名。不能用多个 Client 重复声明同一身份。
- `server_url` 是本机访问中心的根地址。Worker 监听 `listen`（默认 `0.0.0.0:9100`），`advertise_url` 默认自动推断，必须能从 Server 访问。仅在可信网络放行此端口。`nvidia_smi` 默认 `nvidia-smi`，采集失败不影响连接。
- CLI 参数优先于 `MAHOUJIN_SERVER_URL`、`MAHOUJIN_CLIENT_TOKEN`、`MAHOUJIN_CLIENT_ID`、`MAHOUJIN_CLIENT_HOST_ID`、`MAHOUJIN_CLIENT_LISTEN`、`MAHOUJIN_CLIENT_ADVERTISE_URL`、`MAHOUJIN_NVIDIA_SMI`，之后才是 TOML。可用 `MAHOUJIN_CLIENT_CONFIG` 指定路径。
- 同批或跨批次安装同摘要的模型时，Client 会根据 `index.json` 查找本地副本，重新校验后用硬链接复用，不另建模型缓存。请使用支持硬链接的文件系统，替换文件时先移走旧文件，不要原地改写。不会自动覆盖同名不同内容的文件。
- 仅清理 `.mahoujin/<clientId>/<resourceId>/` 下本机的过期暂存：超过 7 天的解压、插件、临时 JSON，以及收到新计划时超过 30 天且不在该计划中的下载分片。当前计划可继续断点续传。清空分配不删除已有模型、插件、安装包或运行时。
- 通过 client token 鉴权后领取 Server 资源策略，只恢复与中心确认清单一致的缓存。若缓存丢失，中心可重建最后成功的分配。失败、取消的变更不会取代上一次分配。不要手改 `active.json`；回退应由 Server 重新分配。
- 任务执行仍经带鉴权的 Worker，按已激活管线版本限制调用。每个 Client 管理一个回环地址上的 ComfyUI。

详见 [中心部署](../docs/server-catalog.md)、[Client 协议](../contracts/README.md) 和 [程序更新](../docs/client-updates.md)。
