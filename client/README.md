# Mahoujin Client

目标机器上的独立 NVIDIA 监控客户端。通过出站 HTTP 定期上报 GPU 核心利用率、显存和温度，不开放监听端口，不代理生成任务，也不依赖 `server` module。

## 独立构建与测试

```powershell
cd client
go test ./...
go build -trimpath -o mahoujin-client.exe ./cmd/mahoujin-client
```

Linux / macOS 将输出名称改为 `mahoujin-client`。项目有独立 `go.mod`，可以单独复制此目录构建；运行契约测试时需要同时保留仓库根目录的 `contracts/`。

## 运行

```powershell
./mahoujin-client.exe --server http://192.168.0.10:9060 --host-id gpu-pc-01 --token '节点 token'
```

参数与环境变量见 [server/README.md](../server/README.md#4-目标机器-gpu-监控)。

## 代码边界

- `cmd/mahoujin-client`：命令行、进程生命周期和定时循环。
- `internal/metrics`：本地 `nvidia-smi` 采集，不包含 HTTP 逻辑。
- `internal/transport`：心跳 HTTP 传输，不执行本地命令。
- `internal/heartbeat`：client 自己的协议 DTO，不导入 server 类型。
- `../contracts`：跨语言、跨项目的版本化协议与双方契约测试样例。

后续可以用其他语言或运行时完整替换此目录，只要继续遵守 `client-heartbeat.v1.schema.json`。
