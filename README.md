# Mahoujin

局域网多机 AI 生成资源调度器。多个 DSH、脚本或其他客户端通过同一 HTTP API 提交生图/音频任务，中心服务选择支持命名管线的空闲资源执行。生成资源（ComfyUI、YuE2 等）由各机器的 `mahoujin-client` 配置并上报，server 负责调度、调用 client、集中保存产物。

本项目不读取 DSH 会话；DSH 电脑只需 HTTP 访问 server，不需要安装 Agent。GPU 机器需要运行 `mahoujin-client`。

## 调度规则

- 推荐每台机器只运行一个 `mahoujin-client`，用 `resources` 声明该机所有生成服务；同一台机器不应为增加并行度起多个 client。ComfyUI 资源只需声明地址，Server 自动发现并关联可执行的 API Format workflow；YuE2 资源只需声明地址，Server 自动创建默认管线。手动 `pipelines` 仍可作为补充或覆盖。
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
skills/     可复制给其他 AI Agent 的 Mahoujin 调用技能、示例与脚本
```

## AI Agent Skill

[skills/mahoujin/](skills/mahoujin/SKILL.md) 面向不使用 MCP 的 AI Agent：通过中心 HTTP API 发现节点和管线、提交 ComfyUI / YuE2 任务、等待并下载产物。整个 `skills/mahoujin/` 目录可以单独复制，附带 Python 标准库调用脚本、示例和本地模拟 Server 测试。

## 组件准备与一键部署

ComfyUI 和 YuE2 的全套组件获取见 [docs/deploy.md](docs/deploy.md)：ComfyUI portable、自定义节点、Qwen-Image 2.1 / FLUX 模型，YuE2 运行库、五个固定模型，以及节点包的构建和目标机部署步骤。

已构建的 YuE2 离线包位于 `release/`（不纳入版本管理）。目标机解压后按包内 `README.md` 依次执行 `verify.ps1`、`configure.ps1`、`start.ps1`。

## 构建部署产物

Windows PowerShell：

```powershell
.\tools\build.ps1 .\release
```

Linux / macOS：

```bash
./tools/build.sh ./release
```

构建全部组件需要 Node.js、npm 和 Go 1.24 或兼容版本；只构建 `web` 只需要 Node.js/npm，只构建 `server` 或 `client` 只需要 Go。参数是产物输出路径，相对路径按当前终端目录解析。默认构建全部组件；只更新某一部分时用 `-p` / `--platform`：

```powershell
# 只更新前端
.\tools\build.ps1 .\release -p web

# 只更新 Server 和 client
.\tools\build.ps1 .\release -p server,client
```

```bash
# 只更新前端
./tools/build.sh ./release -p web

# 只更新 Server 和 client
./tools/build.sh ./release -p server,client
```

可选值为 `all`（默认）、`web`、`server`、`client`，可以组合。旧的 `-Components` / `--components` 仍可用。只构建某个组件时不会动输出目录里的其他文件。前端依赖只在 `node_modules` 缺失，或 `package.json` / `package-lock.json` 比已安装版本新时安装；需要强制重装时加 `-ForceInstall`（PowerShell）或 `--force-install`（bash）。

输出目录包含：

```text
release/
├── mahoujin                    # Windows 为 mahoujin.exe
├── mahoujin-client             # Windows 为 mahoujin-client.exe
└── web/                        # Server 可直接托管的前端静态文件
```

重复构建只替换所选组件（`web/`、`mahoujin`、`mahoujin-client` 中实际构建的部分），保留输出目录中的其他文件。配置文件不再由构建生成，需要时用子命令创建：

```powershell
.\release\mahoujin.exe init-config .\release\mahoujin.toml
# 编辑 .\release\mahoujin.toml 里的 host、token、client_token
.\release\mahoujin.exe --config .\release\mahoujin.toml
```

```bash
./release/mahoujin init-config ./release/mahoujin.toml
# 编辑 ./release/mahoujin.toml
./release/mahoujin --config ./release/mahoujin.toml
```

`init-config` 接受文件路径或目录：传目录时在目录下创建 `mahoujin.toml`。目标文件已存在时拒绝覆盖，确认覆盖加 `--force`。

配置文件名为 `mahoujin.toml` 且在程序目录时，可以省略 `--config`。临时覆盖仍可用 `--host`、`--port`、`--token`、`--client-token` 或对应环境变量。

监听成功后，日志会输出本机控制台 URL；监听所有网卡时还会输出局域网访问 URL。token 没放在命令行时，会读取 `MAHOUJIN_API_TOKEN` 或配置文件。命令行参数可能留在终端历史或被进程查看工具显示，共享机器上建议使用配置文件或环境变量。

## 目标机器资源配置

Server 必须配置 client token：写在 `mahoujin.toml` 的 `client_token`，或用 `--client-token` / `MAHOUJIN_CLIENT_TOKEN`。把 `mahoujin-client` 复制到每台生成机器，用子命令生成配置：

```powershell
.\mahoujin-client.exe init-config .\mahoujin-client.toml
```

```bash
./mahoujin-client init-config ./mahoujin-client.toml
```

生成的文件包含一个 ComfyUI 资源示例。按实际环境修改 `server_url`、`token` 和资源地址；也可以传目录，文件名固定为 `mahoujin-client.toml`。

```toml
server_url = "http://192.168.0.10:8080"
token = "节点 token"

[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
```

`client_id`、`host_id`、`listen`、`advertise_url`、`nvidia_smi`、`interval` 都可以省略，默认值通常够用：前两者默认主机名，`listen` 默认 `0.0.0.0:9100`，`advertise_url` 自动推断。只有同一台机器跑多个 client 时才需要显式设置 `host_id`；Server 无法访问自动推断的 agent 地址时再写 `advertise_url`。

```powershell
.\mahoujin-client.exe --config .\mahoujin-client.toml
```

```bash
./mahoujin-client --config ./mahoujin-client.toml
```

配置文件只需在启动时指定一次，`resources` 是资源声明的唯一来源；修改后重启 client 生效。client 启动日志会逐条打印已声明的资源、provider、管线与自动发现开关。

ComfyUI 资源只写地址即可。Server 在资源首次上线时通过 client agent 读取 ComfyUI 已保存的 **API Format** workflow，之后每 5 分钟同步一次，把可执行 workflow 自动导入为管线并关联到该资源。需要固定管线或手动控制时，仍可在 `pipelines` 中显式声明；显式列表默认关闭自动发现，可用 `auto_pipelines = true` 同时开启。字段与默认规则见 [client/README.md](client/README.md)。

YuE2 资源也只需写地址。它没有可扫描的 workflow，Server 会在首次心跳自动创建默认管线 `yue2-song` 并关联；多台 YuE2 机器共用这个管线名，由调度器选空闲主机。需要不同默认参数时才手动建管线。

client 每 5 秒通过出站 HTTP 上报 `nvidia-smi` 核心利用率、整卡显存、温度、整机 CPU / 内存占用和资源列表，同时监听 `listen` 提供带鉴权的资源反向代理；server 通过它访问 ComfyUI。超过 15 秒没有心跳时，GPU 监控会标记数据过期，超过 30 秒没有心跳时资源被移除。`--once` 可只上报一次并验证配置。

Server 必须能访问 `advertise_url`，防火墙需要放行 `listen` 端口。client token 同时用于心跳和 agent，不能访问管理 API。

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

允许 Mac、iPad 或其他电脑通过局域网访问，在 `server/` 下创建 `mahoujin.toml`：

```toml
host = "0.0.0.0"
port = 8080
token = "替换为足够长的随机 token"
client_token = "替换为节点 token"
web_dir = "../web/dist"
```

```powershell
go run ./cmd/server
```

默认会读取当前目录的 `mahoujin.toml`。不需要局域网访问时，`host` 可以保持 `127.0.0.1`。

打开 `http://<中心电脑IP>:8080`，输入同一个 API token。操作系统防火墙需要允许所选端口。

### 3. 配置生成资源

1. ComfyUI 资源可以只写地址，由 Server 自动发现管线（workflow 必须是 API Format）；YuE2 资源也只写地址，Server 自动创建 `yue2-song`。也可以手动创建管线，或调用 `POST /api/v1/nodes/{id}/discover` 立即同步。
2. 在每台生成机器的 `mahoujin-client.toml` 中声明资源与 `host_id`。ComfyUI / YuE2 资源省略 `pipelines` 即启用自动管线；需要手动控制时再写 `pipelines`。
3. 启动 client，资源会出现在“资源节点”页；同时在“客户端”页可以看到在线客户端数、每个客户端的资源/管线数量和 GPU 占用。client 停止后资源与客户端状态自动消失。
4. 在“任务”中选择管线并提交 JSON input，或通过 HTTP API 提交。

同一个 server 上的所有 client 共用一个 client token。完整配置、示例和 API 见 [server/README.md](server/README.md)；client 配置字段见 [client/README.md](client/README.md)。

## 当前 Provider 状态

- **ComfyUI**：已实现健康检查、模型与 workflow 发现、API Format 管线自动导入与资源关联（首次心跳及每 5 分钟）、提交、历史轮询、取消确认、产物集中下载；所有请求经 client agent 转发。手动创建和自动发现均支持图像、3D 和音频管线。自动发现优先识别 3D 输出（`Save3DAdvanced`、`SaveGLB` 等），其次识别音频输出（`SaveAudio`、`SaveAudioAdvanced` 等），其余默认按图像处理。音效示例见 [tools/sfx/](tools/sfx/README.md)。任务 input 可以直接带参考图（`data:image/...;base64,...` 或 `POST /api/v1/files` 返回的 `file:<id>`），调度到节点后自动上传到该节点 ComfyUI 的 `input/` 目录。
- **YuE2**：client 声明、`/synth` 提交、`/job` 轮询和 multipart 产物下载已接入；默认歌曲管线 `yue2-song` 可自动注册，使用自定义管线时在 client 配置中显式声明。正式批量使用前在目标节点完成一次短生成联调。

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
