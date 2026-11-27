# Mahoujin

局域网多机 AI 生成资源调度器。多个 DSH、脚本或其他客户端通过同一 HTTP API 提交生图/音频任务，中心服务选择支持命名管线的空闲资源执行。生成资源（ComfyUI、YuE2 等）由各机器的 `mahoujin-client` 配置并上报，server 负责调度、调用 client、集中保存产物。

本项目不读取 DSH 会话；DSH 电脑只需 HTTP 访问 server，不需要安装 Agent。GPU 机器需要运行 `mahoujin-client`。

## 调度规则

- 资源在 `mahoujin-client` 配置中声明，心跳时上报给 server。
- 节点 ID 由 `clientId + resourceId` 派生；client 重启后身份不变。
- 同一 `hostId` 同时最多运行一个 GPU 重任务，跨 ComfyUI、YuE2 和不同端口生效。
- 不同 `hostId` 并行执行。
- 资源从心跳中消失或 client 停止上报超过 30 秒后，server 自动移除对应节点；有运行中任务的先停用，任务结束后清理。
- 请求使用 `Idempotency-Key` 防止客户端重试创建重复任务。
- 远端执行状态不确定时锁定整个主机；确认实际 GPU 空闲后才能在 UI 解锁。

## 目录

```text
server/     Go Server、调度器、Provider、SQLite、HTTP API
client/     独立 Go module，目标机器资源配置、GPU 心跳与资源反向代理
contracts/  server/client 跨语言心跳协议、agent 协议与契约测试样例
web/        Vue 3 + TypeScript 响应式控制台
```

## 构建部署产物

Windows PowerShell：

```powershell
.\tools\build.ps1 .\release
```

Linux / macOS：

```bash
./tools/build.sh ./release
```

构建机需要 Node.js、npm 和 Go 1.24 或兼容版本。参数是产物输出路径，相对路径按当前终端目录解析。脚本根据 `package-lock.json` 安装前端依赖，然后构建当前操作系统和架构的 Server 与 client。输出目录包含：

```text
release/
├── mahoujin                    # Windows 为 mahoujin.exe
├── mahoujin-client             # Windows 为 mahoujin-client.exe
├── mahoujin-client.example.json
└── web/                        # Server 可直接托管的前端静态文件
```

重复构建会替换两个可执行文件、配置样例和 `web/`，保留输出目录中的其他文件。程序会自动托管同目录下的 `web/`，通过 `--host` 和 `--port` 指定监听地址与端口，例如：

```powershell
.\release\mahoujin.exe --host 0.0.0.0 --port 8080 --token '替换为管理 token' --client-token '替换为节点 token'
```

```bash
./release/mahoujin --host 0.0.0.0 --port 8080 --token '替换为管理 token' --client-token '替换为节点 token'
```

监听成功后，日志会输出本机控制台 URL；监听所有网卡时还会输出局域网访问 URL。未提供 `--token` 时仍读取 `MAHOUJIN_API_TOKEN`。命令行参数可能留在终端历史或被进程查看工具显示，共享机器上建议改用环境变量。

## 目标机器资源配置

Server 必须配置 `--client-token` 或 `MAHOUJIN_CLIENT_TOKEN`。把 `mahoujin-client` 复制到每台生成机器，按 [client/mahoujin-client.example.json](client/mahoujin-client.example.json) 创建配置文件：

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
.\mahoujin-client.exe --config .\mahoujin-client.json
```

```bash
./mahoujin-client --config ./mahoujin-client.json
```

client 每 5 秒通过出站 HTTP 上报 `nvidia-smi` 核心利用率、整卡显存、温度和资源列表，同时监听 `listen` 提供带鉴权的资源反向代理；server 通过它访问 ComfyUI。`host-id` 必须作为 `hostId` 与配置文件一致；超过 15 秒没有心跳时，GPU 监控会标记数据过期，超过 30 秒没有心跳时资源被移除。`--once` 可只上报一次并验证配置。

Server 必须能访问 `advertiseUrl`，防火墙需要放行 `listen` 端口。client token 同时用于心跳和 agent，不能访问管理 API。

## 快速启动

### 1. 构建前端

```powershell
cd web
npm install
npm run build
```

### 2. 启动中心服务

仅供本机开发：

```powershell
cd ../server
go run ./cmd/server
```

允许 Mac、iPad 或其他电脑通过局域网访问：

```powershell
$env:MAHOUJIN_ADDR = '0.0.0.0:8080'
$env:MAHOUJIN_API_TOKEN = '替换为足够长的随机 token'
$env:MAHOUJIN_WEB_DIR = '../web/dist'
go run ./cmd/server
```

打开 `http://<中心电脑IP>:8080`，输入同一个 API token。操作系统防火墙需要允许所选端口。

### 3. 配置生成资源

1. 在“管线管理”创建管线（ComfyUI workflow 必须是 API Format），或用 `POST /api/v1/nodes/{id}/discover` 从 ComfyUI 导入。
2. 在每台生成机器的 `mahoujin-client.json` 中声明资源、`hostId` 和支持的管线。
3. 启动 client，资源会出现在“资源节点”页；client 停止后自动消失。
4. 在“任务”中选择管线并提交 JSON input，或通过 HTTP API 提交。

同一个 server 上的所有 client 共用一个 client token。完整配置、示例和 API 见 [server/README.md](server/README.md)；client 配置字段见 [client/README.md](client/README.md)。

## 当前 Provider 状态

- **ComfyUI**：已实现健康检查、模型与 workflow 发现、API Format 管线同步、提交、历史轮询、取消确认、产物集中下载；所有请求经 client agent 转发。
- **YuE2**：资源已可由 client 声明和上报；具体 HTTP Adapter 等待实际请求/响应格式，当前资源保持离线，不参与调度。

## 验证

```powershell
cd server
go test ./...

cd ../client
go test ./...

cd ../web
npm test
npm run build
```
