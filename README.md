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
