# Mahoujin Client（执行端）

Server 通过心跳下发执行配置、管线和完整依赖。Client 按分配校验文件、安装依赖、运行任务并报告状态。工作流 JSON 和资源目录只放在 Server。

## 构建与启动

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

在执行机设置 `MAHOUJIN_SYNC_KEY`（至少 32 字节，不复用管理或节点 token）。使用 Server `init-config --comfyui` 时，从安全渠道获取 Server 的 `secrets/sync.key` 内容和 `secrets/catalog.pub` 公钥；若 Server 已设置 `MAHOUJIN_SYNC_KEY` 环境变量，则使用该变量的值替代文件内容。无需 `[[resources]]`、管线目录、ComfyUI 地址或预选安装包。**没有同步密钥且未配置 `[client]` 时仅上报监控**；显式配置 `[client]` 却缺少密钥会报错。`--once` 只发送一次监控，不部署、不启动服务。

## 本机信任边界

[配置模板](mahoujin-client.example.toml) 中的 `[client]` 只限定本机可用目录、密钥环境变量和授权。`root` 默认是 Client 配置所在目录，运行时、模型、插件和本机状态放在 `<client.root>/assets/comfyui/`。复用已有 ComfyUI 时，用 `comfyui_dir` 直接指定含 `models/` 的数据目录，不再追加路径。相对路径按 Client TOML 所在目录解析。不要把用户目录或整个磁盘作为 ComfyUI 数据目录。

```toml
[client]
root = '.'
# comfyui_dir = 'D:\Tools\ComfyUI\ComfyUI'  # 已有环境才设置
```

安装运行时或插件时，在 `[client]` 填入 `server_public_key` 或设置 `MAHOUJIN_SERVER_PUBLIC_KEY`，见[配置样例](mahoujin-client.example.toml)。这是 Server 的目录签名公钥。运行时、插件、wheel 和对应的摘要由中心统一维护。Client 仅在获分配便携包后使用内置启动器。已有外部环境若要安装 wheel，可指定本机 `plugin_python` 路径。[缓存加速](../docs/lan-deployment.md) 默认关闭。

## 接入与恢复

- 默认每 5 秒同步，允许 2–10 秒。`client_id` 绑定分配，必须稳定且唯一。`host_id` 绑定物理机 GPU 互斥，两者默认主机名。不能用多个 Client 重复声明同一身份。
- `server_url` 是本机访问中心的根地址。Worker 监听 `listen`（默认 `0.0.0.0:9100`），`advertise_url` 默认自动推断，必须能从 Server 访问。仅在可信网络放行此端口。`nvidia_smi` 默认 `nvidia-smi`，采集失败不影响连接。
- CLI 参数优先于 `MAHOUJIN_SERVER_URL`、`MAHOUJIN_CLIENT_TOKEN`、`MAHOUJIN_CLIENT_ID`、`MAHOUJIN_CLIENT_HOST_ID`、`MAHOUJIN_CLIENT_LISTEN`、`MAHOUJIN_CLIENT_ADVERTISE_URL`、`MAHOUJIN_NVIDIA_SMI`，之后才是 TOML。可用 `MAHOUJIN_CLIENT_CONFIG` 指定路径。
- 通过签名握手领取 Server 资源策略，只恢复与中心确认清单一致的缓存。若缓存丢失，中心可重建最后成功的分配。失败、取消的变更不会取代上一次分配。不要手改 `active.json`；回退应由 Server 重新分配。
- 任务执行仍经带鉴权的 Worker，按已激活管线版本限制调用。每个 Client 管理一个回环地址上的 ComfyUI。

详见 [中心部署](../docs/server-catalog.md)、[Client 协议](../contracts/README.md) 和 [程序签名更新](../docs/client-updates.md)。
