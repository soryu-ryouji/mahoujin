# Mahoujin

局域网多机 AI 生成资源调度器。多个 DSH、脚本或其他客户端通过同一 HTTP API 提交生图/音频任务，中心服务选择支持命名管线的空闲节点。

本项目不读取 DSH 会话，也不要求在 DSH 电脑安装 Agent。

## 调度规则

- 节点按管理员填写的 `hostId` 归入物理主机。
- 同一 `hostId` 同时最多运行一个 GPU 重任务，跨 ComfyUI、YuE2 和不同端口生效。
- 不同 `hostId` 并行执行。
- 请求使用 `Idempotency-Key` 防止客户端重试创建重复任务。
- 远端执行状态不确定时锁定整个主机；确认实际 GPU 空闲后才能在 UI 解锁。

## 目录

```text
server/   Go Controller、调度器、Provider、SQLite、HTTP API
web/      Vue 3 + TypeScript 响应式控制台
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

构建机需要 Node.js、npm 和 Go 1.24 或兼容版本。参数是产物输出路径，相对路径按当前终端目录解析。脚本根据 `package-lock.json` 安装前端依赖，然后构建当前操作系统和架构的 Controller。输出目录包含：

```text
release/
├── mahoujin         # Windows 为 mahoujin.exe
└── web/             # Controller 可直接托管的前端静态文件
```

重复构建会替换 `mahoujin` 和 `web/`，保留输出目录中的其他文件。程序会自动托管同目录下的 `web/`，通过 `--host` 和 `--port` 指定监听地址与端口，例如：

```powershell
.\release\mahoujin.exe --host 0.0.0.0 --port 8080 --token '替换为足够长的随机 token'
```

```bash
./release/mahoujin --host 0.0.0.0 --port 8080 --token '替换为足够长的随机 token'
```

监听成功后，日志会输出本机控制台 URL；监听所有网卡时还会输出局域网访问 URL。未提供 `--token` 时仍读取 `MAHOUJIN_API_TOKEN`。命令行参数可能留在终端历史或被进程查看工具显示，共享机器上建议改用环境变量。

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
go run ./cmd/controller
```

允许 Mac、iPad 或其他电脑通过局域网访问：

```powershell
$env:MAHOUJIN_ADDR = '0.0.0.0:8080'
$env:MAHOUJIN_API_TOKEN = '替换为足够长的随机 token'
$env:MAHOUJIN_WEB_DIR = '../web/dist'
go run ./cmd/controller
```

打开 `http://<中心电脑IP>:8080`，输入同一个 API token。操作系统防火墙需要允许所选端口。

### 3. 配置生成资源

1. 在“管线管理”创建 ComfyUI **API Format** workflow 模板。
2. 在“节点管理”注册每台 ComfyUI 的地址、对应管线和物理 `hostId`。
3. 同一电脑上的所有生成节点必须填写相同 `hostId`。
4. 在“任务”中选择管线并提交 JSON input，或通过 HTTP API 提交。

完整配置、示例和 API 见 [server/README.md](server/README.md)。前端开发命令见 [web/README.md](web/README.md)。

## 当前 Provider 状态

- **ComfyUI**：已实现健康检查、提交、历史轮询、取消确认、产物集中下载。
- **YuE2**：已纳入统一节点和管线模型；具体 HTTP Adapter 等待实际请求/响应格式，当前登记后不会参与调度。

## 验证

```powershell
cd server
go test ./...

cd ../web
npm test
npm run build
```
