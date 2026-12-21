# Mahoujin

Client 定义并发布管线，持有上游凭据并执行任务。AI Agent、DSH 和 Web 通过 Server 读取当前管线目录。Server 汇总资源状态、调度任务，保存版本快照和产物。

```text
Agent / DSH / Web  →  Server  →  Client A  →  ComfyUI
                              →  Client B  →  HTTP Job 网关（语音、图像等）
```

同一个 Client 也可以同时提供两类资源。调用方只需访问 Server。新部署先配置 Server 的 `client_token`，再按 [Client 示例](client/mahoujin-client.example.toml) 声明资源，启动后在资源页检查类型和权限。协议见 [contracts](contracts/README.md)。

## 选择接入方式

- Client 可在 `pipeline_files` 中指定[管线文件](contracts/pipeline.v1.schema.json)，也可自动发现 ComfyUI API Format 工作流。名称、说明和执行配置均由 Client 提供。同名同内容共享，冲突时保留原版本并提示。
- 独立推理服务或云端网关可实现 [HTTP Job 协议](contracts/pipelines.md)，用 Client 的 `[[resources]]` 声明网关地址、并发和允许执行的管线。
- `GET /api/v1/providers` 返回已启用的后端与能力。`GET /api/v1/pipelines` 一次返回全部管线的使用说明、输入契约、产物要求、版本和可用状态。无在线资源的管线置灰，最后一个发布者撤回或改名后移除旧名。任务入队后固定版本，调用方可以传 `pipelineRevision` 拒绝过期提交。

## 调度规则

- 推荐每台机器只运行一个 `mahoujin-client`，用 `resources` 声明该机所有生成服务；同一台机器不应为增加并行度起多个 client。ComfyUI 资源只需声明地址，Client 发现并由 Server 关联可执行的 API Format workflow。
- 节点 ID 由 `clientId + resourceId` 派生；client 重启后身份不变。
- 同一 `hostId` 同时最多运行一个 GPU 重任务，跨多个 ComfyUI 实例和不同端口生效。
- 不同 `hostId` 并行执行。
- 资源从心跳中消失或 client 停止上报超过 30 秒后，server 自动移除对应节点；有运行中任务的先停用，任务结束后清理。
- 请求使用 `Idempotency-Key` 防止客户端重试创建重复任务。
- HTTP Job 按资源的 `capacity` 独立并发，状态未知时只保留一个槽位。GPU 执行状态不确定时锁定整个主机；确认实际 GPU 空闲后才能在 UI 解锁。

## 目录

```text
server/     Go Server、调度器、Client 调用、SQLite、HTTP API
client/     独立 Go module，目标机器资源配置、GPU 心跳与执行驱动
contracts/  server/client 跨语言心跳协议、执行协议与契约测试样例
logging/    Server 和 Client 共用的日志格式与级别配置
web/        Vue 3 + TypeScript 响应式控制台
skills/     可复制给其他 AI Agent 的 Mahoujin 调用技能、示例与脚本
```

## AI Agent Skill

[skills/mahoujin/](skills/mahoujin/SKILL.md) 面向不使用 MCP 的 AI Agent：通过中心 HTTP API 发现节点和管线、提交 ComfyUI 任务、等待并下载产物。整个 `skills/mahoujin/` 目录可以单独复制，附带 Python 标准库调用脚本、示例和本地模拟 Server 测试。

## 组件准备与一键部署

组件获取见 [docs/deploy.md](docs/deploy.md)：ComfyUI portable、自定义节点、图像与 3D 模型、Stable Audio 音效工作流。

Server 首次启动时自动创建 SQLite 数据库和表。接口定义见[管线与执行协议](contracts/pipelines.md)。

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
├── updater                     # Client 自动更新助手，Windows 为 updater.exe
└── web/                        # Server 可直接托管的前端静态文件
```

重复构建只替换所选组件（`web/`、`mahoujin`、`mahoujin-client`、`updater` 中实际构建的部分），保留输出目录中的其他文件。配置文件不再由构建生成，需要时用子命令创建：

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

## Client 自动更新

首次部署时将 `updater` 与 Client 放在同一目录，并在 Client 配置中填写 `update_public_key`。以后向 Server 的 `data_dir/client-updates/` 发布一次签名版本即可。Client 通过心跳发现新版，空闲后重启，启动失败会回滚。控制台的“客户端”页显示当前版本、最新版本及进度。见[构建和发布说明](docs/client-updates.md)。

## 运行日志

Server 和 Client 默认向标准输出写入 `console` 格式的 `info` 日志。终端按级别着色，重定向时使用纯文本。设置 `NO_COLOR` 可以关闭颜色。

```text
12-21 16:03:42.741  INFO   Server  任务已入队 · job_2ccc8c87d893 · 管线 voice-preview · 类型 audio
12-21 16:03:42.850  INFO   Server  任务已分配 · job_2ccc8c87d893 · 管线 voice-preview · 客户端 voice-client · 资源 studio · 排队 108ms
12-21 16:03:42.851  INFO   Client  上游已接单 · job_2ccc8c87d893 · 资源 studio · 管线 voice-preview
12-21 16:03:42.858  INFO   Server  任务完成 · job_2ccc8c87d893 · 管线 voice-preview · 产物 1 · 用时 117ms
```

用同一段 `job_` 前缀对照两端记录。控制台默认显示任务 ID 的前 12 位十六进制字符。调用 API 时使用完整 ID，可从 `debug` 控制台或 JSON 的 `job_id` 获取。Server 的完成用时包含排队和产物保存，Client 的上游完成用时是等待上游返回的时间。

| TOML 顶层字段 | 环境变量 | 命令行 | 可选值 |
|---|---|---|---|
| `log_format` | `MAHOUJIN_LOG_FORMAT` | `--log-format` | `console`、`json` |
| `log_level` | `MAHOUJIN_LOG_LEVEL` | `--log-level` | `debug`、`info`、`warn`、`error` |

命令行优先于环境变量，环境变量优先于 TOML。请将字段写在首个 `[[resources]]` 之前。`json` 每行输出一个对象，保留完整任务 ID 和数值型 `elapsed_ms`。例如在排查 Client 执行问题时运行以下命令。

```powershell
.\mahoujin-client.exe --config .\mahoujin-client.toml --log-format json --log-level debug
```

## 局域网部署资源包

在 Server 的 `catalog_file` 中指定 GitHub、Hugging Face 和 PyPI wheel 下载链接、SHA-256 和相对安装路径。目录用 `depends_on` 声明包依赖，不预设机器。Server 自动缓存，在 Web 给在线 Client 选包后，Client 主动拉取并安装所需的 ComfyUI、经本机授权的插件及离线 Python 依赖、模型和管线；其他 Client 的可信副本只作可选加速。[ComfyUI 样例](client/examples/comfyui/README.md#给在线-client-部署)可按单条管线安装，游戏版和高精版 3D 管线共用一套模型。支持断点续传、校验和空闲切换。默认关闭。见[中心资源目录与首次部署](docs/server-catalog.md)，也可[显式选择源 Client 直传](docs/lan-deployment.md)。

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

`client_id`、`host_id`、`listen`、`advertise_url`、`nvidia_smi`、`interval` 都可以省略，默认值通常够用：前两者默认主机名，`listen` 默认 `0.0.0.0:9100`，`advertise_url` 自动推断。只有同一台机器跑多个 client 时才需要显式设置 `host_id`；Server 无法访问自动推断的 执行地址时再写 `advertise_url`。

```powershell
.\mahoujin-client.exe --config .\mahoujin-client.toml
```

```bash
./mahoujin-client --config ./mahoujin-client.toml
```

配置文件只需在启动时指定一次，`resources` 是资源声明的唯一来源；修改后重启 client 生效。client 启动日志会逐条打印已声明的资源、provider、管线与自动发现开关。

已独立运行的 ComfyUI 只写地址即可。如果希望 Client 启动时自动拉起本机 ComfyUI 或 HTTP Job，可在资源中配置 [`start_command` 和 `start_dir`](client/README.md#随-client-启动本机资源)，已运行的服务会直接复用。

资源首次上线时 Client 读取 ComfyUI 已保存的 **API Format** workflow，之后每 5 分钟同步一次，把可执行 workflow 自动导入为管线并关联到该资源。需要自定义名称或说明时，可在 `pipeline_files` 中列出本地 JSON 文件；显式列表默认关闭自动发现，可用 `auto_pipelines = true` 同时开启。字段与默认规则见 [client/README.md](client/README.md)。

client 每 5 秒通过出站 HTTP 上报 `nvidia-smi` 核心利用率、整卡显存、温度、整机 CPU / 内存占用和资源列表，同时监听 `listen` 提供带鉴权的执行接口。超过 15 秒没有心跳时，GPU 监控会标记数据过期，超过 30 秒没有心跳时资源被移除。`--once` 可只上报一次并验证配置。

Server 必须能访问 `advertise_url`，防火墙需要放行 `listen` 端口。client token 同时用于心跳和执行接口，不能访问管理 API。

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

1. 在每台生成机器的 `mahoujin-client.toml` 中声明资源与 `host_id`。ComfyUI 资源省略 `pipeline_files` 即启用自动发现，工作流必须是 API Format。
2. 如需定制管线，可将[示例](server/examples/comfyui-txt2img.pipeline.json)放在 TOML 同目录，修改后在资源中加入 `pipeline_files = ["comfyui-txt2img.pipeline.json"]`。
3. 启动 client，资源会出现在“资源节点”页；同时在“客户端”页可以看到在线客户端数、每个客户端的资源/管线数量和 GPU 占用。client 停止后资源与客户端状态自动消失。
4. 通过 Skill 或 HTTP API 提交 JSON input，在“任务”中查看执行结果。

同一个 server 上的所有 client 共用一个 client token。完整配置、示例和 API 见 [server/README.md](server/README.md)；client 配置字段见 [client/README.md](client/README.md)。

## 当前 Provider 状态

- **HTTP Job** 支持远端异步图像、音频、3D 和视频任务。按池限制并发，未知任务保留单个名额。配置和示例见[接入协议](contracts/pipelines.md)。

- **ComfyUI**：已实现健康检查、模型与 workflow 发现、API Format 管线自动导入与资源关联（首次心跳及每 5 分钟）、提交、历史轮询、取消确认、产物集中下载；上游请求由 Client 执行。文件发布和自动发现均支持图像、3D 和音频管线。自动发现优先识别 3D 输出（`Save3DAdvanced`、`SaveGLB` 等），其次识别音频输出（`SaveAudio`、`SaveAudioAdvanced` 等），其余默认按图像处理。音效示例见 [tools/sfx/](tools/sfx/README.md)。任务 input 可以直接带参考图（`data:image/...;base64,...` 或 `POST /api/v1/files` 返回的 `file:<id>`），调度到节点后自动上传到该节点 ComfyUI 的 `input/` 目录。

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
