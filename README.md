# Mahoujin

Server 统一管理资源、管线和每台执行机的版本分配。AI Agent、DSH、CLI 和 Web 只访问 Server。

## 架构图

箭头表示请求方向。每台执行机上的 Client 通过心跳[领取部署计划](#资源分配时序图)，Server 通过 Client 的 Worker 接口[派发任务并取回产物](#任务执行时序图)。

```mermaid
flowchart TB
    Web["Web 控制台"] -->|分配资源、监控任务| API
    Caller["Agent / DSH / CLI"] -->|提交任务、下载产物| API

    subgraph Server[" "]
        API["Mahoujin Server<br/>HTTP API · /api/v1"]
        API --- DB[("SQLite<br/>分配、任务、快照")]
        API --> Catalog["资源目录与分配"]
        API --> Scheduler["任务队列与调度"]
        API --- Files["文件存储<br/>缓存、输入、产物"]
    end

    subgraph Client["mahoujin-client"]
        Sync["心跳与资源同步"]
        Worker["Worker 执行接口"]
    end

    Sync -->|领取计划、下载资源| Catalog
    Scheduler -->|派发任务、取回产物| Worker
    Sync -->|核验节点与模型| Comfy["本机 ComfyUI"]
    Worker -->|提交、查询、下载| Comfy
```

## 访问凭据

Server 的 `init-config` 为管理员和执行机分别生成凭据。管理员在 Web「用户管理」为每个人创建账号，个人令牌只在创建或签发时显示一次。

| 凭据 | 使用方 | 用途 |
|---|---|---|
| 个人令牌 | Web、Agent、CLI | 查看管线和排队统计，提交并管理自己的任务、参考文件与产物 |
| `admin_token` | 内置管理员 Web、Agent、CLI | 提交自己的生成任务；查看、取消、删除全站任务和产物；用户管理、资源分配与历史清理 |
| `client_token` | Server 和执行机 | Client 心跳、资源和更新下载、Server 调用 Worker |

执行机只填写 `server_url` 和 `token`，其中 `token` 的值是 Server 的 **`client_token`**。运行时、插件和自动更新不需要额外配置密钥。所有执行机共享节点权限，请仅在可信网络部署，跨网络使用 HTTPS 或加密组网。文件摘要用于检查内容是否匹配，不能代替 Server 身份验证。

**从共享 Token 升级**时，先停止 Server 并备份数据库和数据目录，再同时更新 Server 与 Web。首次启动自动迁移 SQLite。旧的 Server `token`、`--token` 和 `MAHOUJIN_API_TOKEN` 均不再授予管理权限。若未另设新的 `admin_token`，首次升级会在 `data_dir/admin.token` 生成管理员令牌，日志仅提示文件位置。执行机配置不用改。旧任务没有可靠归属，仅管理员可访问。详见[账号与升级](server/README.md#账号与升级)。

升级旧配置时，移除 `runtime.toml` 顶层的 `key_env`、`key_file`、`signing_key_file`，以及 Client 配置顶层的 `update_public_key` 和 `[client]` 下的 `key_env`、`server_public_key`。这些旧字段现在会被报告为未知字段。

## 中心分配

- Server 在 `mahoujin.toml` 用 `runtime_file` 指向 [runtime.toml](server/deploy/runtime.toml)。`[runtime.comfyui]` 管理 ComfyUI 策略，管线、安装入口和资源分别放在其 `pipelines`、`entries`、`assets` 下。见[中心部署](docs/server-catalog.md)和[同步协议](contracts/README.md)。
- 在 Web 为在线 Client 追加、替换或清空分配。每个 Client 管理一个回环地址上的 ComfyUI。只有 Server 分配并确认启用的管线才参与调度。
- `GET /api/v1/providers` 返回已启用的后端与能力。`GET /api/v1/pipelines` 一次返回全部管线的使用说明、输入契约、产物要求、版本和可用状态。无在线资源的管线置灰，最后一台执行机撤下管线后移除对应路由。任务入队后固定版本，调用方可以传 `pipelineRevision` 拒绝过期提交。

### 资源分配时序图

```mermaid
sequenceDiagram
    participant W as Web 控制台
    participant S as Server
    participant C as Client

    C->>S: 首次心跳（clientId、hostId）
    S-->>C: 返回执行配置
    C->>S: 上报 Worker 地址和安装状态
    W->>S: POST /api/v1/deployments
    S-->>W: 202 已创建部署计划
    S->>S: 按需缓存资源包及依赖
    C->>S: 周期心跳（默认每 5 秒）
    S-->>C: 缓存就绪后返回完整清单（sync.pull）
    C->>S: 请求本机缺少的文件
    S-->>C: 返回资源文件
    C->>C: 校验文件、安装依赖、核验节点与模型
    C->>S: 心跳上报待切换状态（draining）
    S->>S: 暂停派单，确认主机空闲
    S-->>C: 允许切换（sync.activate）
    C->>S: 激活后上报已安装的版本清单
    S->>C: 版本匹配后发起健康检查（check）
    C-->>S: 检查通过，节点可接单
```

## 调度规则

- 推荐每台机器只运行一个 `mahoujin-client`。只有与 Server 分配的版本完全一致且通过环境检查的管线才开放调度。
- 节点 ID 由 `clientId + resourceId` 派生；client 重启后身份不变。
- 同一 `hostId` 同时最多运行一个 GPU 重任务。
- 不同 `hostId` 并行执行。
- Client 超过 15 秒未上报时暂停派单，超过 30 秒清理空闲节点。有运行中任务的保留恢复路由。分配随 `clientId` 保留。
- 请求使用 `Idempotency-Key` 防止客户端重试创建重复任务。
- 执行状态不确定时锁定整个主机。确认实际 GPU 空闲后才能在 UI 解锁。

### 任务执行时序图

以新建并成功完成的 ComfyUI 任务为例。调用方可以随时用 `GET /api/v1/jobs/{id}` 查询进度，任务成功后从 Server 下载产物，无需连接执行机。

```mermaid
sequenceDiagram
    participant A as 调用方
    participant S as Server
    participant C as Client
    participant G as 本机 ComfyUI

    A->>S: POST /api/v1/jobs<br/>携带 Idempotency-Key
    S->>S: 校验输入，固定管线版本并入队
    S-->>A: 202 已入队，返回任务 ID
    S->>S: 在空闲主机上选择匹配的在线节点
    S->>C: submit（管线快照与输入）
    C->>G: POST /prompt
    G-->>C: prompt_id
    C-->>S: 远端任务 ID
    S->>C: wait（远端任务 ID）
    C->>G: 轮询 /history/{prompt_id}
    opt 有进度事件
        G-->>C: WebSocket 节点进度
        C-->>S: 通过 wait 响应流回传进度
    end
    G-->>C: 生成完成，返回产物引用
    C-->>S: 返回产物引用
    loop 逐个保存产物
        S->>C: download（产物引用）
        C->>G: GET /view
        G-->>C: 文件流
        C-->>S: 转发文件流
    end
    S->>S: 全部保存后标记为 succeeded
    A->>S: GET /api/v1/jobs/{id}
    S-->>A: 任务状态与产物下载地址
    A->>S: GET /api/v1/artifacts/{id}/content
    S-->>A: 产物文件
```

## 目录

```text
server/     Go Server、调度器、Client 调用、SQLite、HTTP API
client/     独立 Go module，目标机器资源配置、GPU 心跳与执行驱动
contracts/  server/client 跨语言心跳协议、执行协议与契约测试样例
logging/    Server 和 Client 共用的日志格式与级别配置
web/        Vue 3 + TypeScript 响应式控制台
skills/     可独立分发给 AI Agent 的 HTTP 接口说明和请求示例
```

## AI Agent Skill

[试用指南](skills/mahoujin/README.md) · [Agent 指令](skills/mahoujin/SKILL.md) · [HTTP 接口](skills/mahoujin/references/api.md) · [管线示例](skills/mahoujin/references/comfyui.md)

Skill 只包含 Markdown，可以通过 PowerShell、curl 或内置 HTTP 工具调用。它使用 `SKILL.md` 指定的内网地址，从该文件的 `token=` 读取个人令牌或管理员密钥。可为同一账号分别签发 Web 和 Agent 令牌，两者共享本人的历史记录；管理员可查看和管理全站记录与产物。

分发时只压缩仓库中的 `mahoujin` 技能文件夹并保留 `references/`，不要打包个人安装目录或令牌。升级时替换每台机器上的旧版 Skill，避免继续使用旧共享凭据。

[可选 Python 命令行工具](tools/mahoujin-cli/README.md) 供手动调用和本地模拟测试使用，不属于 Skill。

## 组件准备与一键部署

组件获取见 [docs/deploy.md](docs/deploy.md)：ComfyUI portable、自定义节点、图像与 3D 模型、Stable Audio 音效、Qwen3-TTS 音色设计和参考配音。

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

重复构建只替换所选组件，保留已有配置、密钥和数据。首次部署局域网 Server 时，用以下命令将[内置配置](server/deploy/)写入发布目录。**启动后监听 `0.0.0.0:8080`**，只在可信网络开放。Server 按分配或手动预缓存下载所选包及依赖，不会在首次启动时下载全部资源（全部去重约 33.8 GiB）。`--check-config` 只读，不创建目录、数据库或下载文件。

```powershell
.\release\mahoujin.exe init-config --comfyui .\release
.\release\mahoujin.exe --check-config --config .\release\mahoujin.toml
.\release\mahoujin.exe --config .\release\mahoujin.toml
```

```bash
./release/mahoujin init-config --comfyui ./release
./release/mahoujin --check-config --config ./release/mahoujin.toml
./release/mahoujin --config ./release/mahoujin.toml
```

`init-config` 接受文件路径或已有目录。`--comfyui` 生成带独立随机 token 的 `mahoujin.toml`、`runtime.toml` 和 `assets/comfyui/`，上述任一目标已存在时拒绝覆盖，不支持 `--force`。升级时直接重新构建，不要重新初始化。只需本机监控时省略 `--comfyui`，默认 `127.0.0.1:8080`；基础配置用 `--force` 覆盖会重新生成 token。

配置文件名为 `mahoujin.toml` 且在程序目录时，可以省略 `--config`。临时覆盖仍可用 `--host`、`--port`、`--admin-token`、`--client-token` 或对应环境变量。

监听成功后，日志会输出本机控制台 URL，监听所有网卡时还会输出局域网访问 URL。内置管理员可通过 `MAHOUJIN_ADMIN_TOKEN` 或配置文件指定凭据，避免在命令行留下密钥。

## Client 自动更新

首次部署时将 `updater` 与 Client 放在同一目录。**Client 发版只修改 [client/version.toml](client/version.toml)**，不要在脚本或命令里另写版本号。在 `client/` 运行 `go run ./cmd/client-release -out <Server 的 data_dir/client-updates 目录>` 即可发布。Client 通过心跳发现新版，空闲后重启，启动失败会回滚。控制台的“客户端”页显示当前版本、最新版本及进度。见[构建和发布说明](docs/client-updates.md)。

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

命令行优先于环境变量，环境变量优先于 TOML。请将字段写在 `[client]` 之前。`json` 每行输出一个对象，保留完整任务 ID 和数值型 `elapsed_ms`。例如在排查 Client 执行问题时运行以下命令。

```powershell
.\mahoujin-client.exe --config .\mahoujin-client.toml --log-format json --log-level debug
```

## 局域网部署资源包

在 Server 的 `runtime.toml` 中指定上游下载链接、SHA-256 和相对安装路径。Server 和 Client 都按清单的 `path` 将文件放在各自的 `assets/comfyui/` 下，按 `runtimes/`、`plugins/`、`models/` 分类。工作流 `pipelines/` 只在 Server 配置。可在启动前[手动放入已有文件](docs/server-catalog.md#手动导入与下载目录)，校验通过后直接复用。目录用 `depends_on` 声明包依赖，不预设机器。在 Web 给在线 Client 选包后，Server 按需缓存并校验，Client 再主动拉取并安装所需的 ComfyUI、插件及离线 Python 依赖、模型和管线；其他 Client 的可信副本只作可选加速。[内置 ComfyUI 目录](server/deploy/assets/comfyui/README.md#给在线-client-部署)可按单条管线安装，游戏版和高精版 3D 管线共用一套模型。支持断点续传、校验和空闲切换。未配置目录时仅监控。见[首次部署](docs/server-catalog.md)和[可选缓存加速](docs/lan-deployment.md)。

## 连接执行机

Server 必须配置 client token：写在 `mahoujin.toml` 的 `client_token`，或用 `--client-token` / `MAHOUJIN_CLIENT_TOKEN`。把 `mahoujin-client` 复制到每台生成机器，用子命令生成配置：

```powershell
.\mahoujin-client.exe init-config .\mahoujin-client.toml
```

```bash
./mahoujin-client init-config ./mahoujin-client.toml
```

将 `server_url` 改为 Server 的实际地址，`token` 填 Server 的 `client_token` 即可。**不要把整个发布目录或管理 token 交给 Client**。见[接入说明](docs/server-catalog.md#2-client-配置)。

```toml
server_url = "http://192.168.0.10:8080"
token = "节点 token"
```

`client_id`、`host_id`、`listen`、`advertise_url`、`nvidia_smi`、`interval` 都可以省略，默认值通常够用：前两者默认主机名，`listen` 默认 `0.0.0.0:9100`，`advertise_url` 自动推断。只有同一台机器跑多个 client 时才需要显式设置 `host_id`；Server 无法访问自动推断的 执行地址时再写 `advertise_url`。

```powershell
.\mahoujin-client.exe --config .\mahoujin-client.toml
```

```bash
./mahoujin-client --config ./mahoujin-client.toml
```

资源端口、类型、上传权限、便携版启动策略和管线全部由 Server 目录决定。本机可设置数据根和缓存权限，见 [Client 配置](client/README.md)。未获分配不会安装或启动运行时。

client 每 5 秒通过出站 HTTP 上报 `nvidia-smi` 核心利用率、整卡显存、温度、整机 CPU / 内存占用和安装状态，同时监听 `listen` 提供带鉴权的执行接口。超过 15 秒没有心跳时，GPU 监控会标记数据过期，超过 30 秒没有心跳时资源被移除。`--once` 可只上报一次并验证配置。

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
admin_token = "替换为仅管理员保管的新随机令牌"
client_token = "替换为节点 token"
web_dir = "../web/dist"
```

```powershell
go run ./cmd/server
```

默认会读取当前目录的 `mahoujin.toml`。不需要局域网访问时，`host` 可以保持 `127.0.0.1`。

打开 `http://<中心电脑IP>:8080`，管理员首次用 `admin_token` 登录，再从「用户管理」新建用户。其他人输入各自的个人令牌。仅回环开发且未配置管理员令牌时，凭据保存在 `data_dir/admin.token`。

### 3. 配置生成资源

1. 用 `init-config --comfyui` 部署[资源目录及管线 JSON](server/deploy/assets/comfyui/README.md)。可先在 Web「服务器资源」预缓存需要的包，或在分配时自动缓存。
2. 按[连接执行机](#连接执行机)填写 Server 地址和节点 token，启动 Client，确认其稳定的 `client_id` 和 `host_id`。
3. 在“客户端”页选择在线 Client，分配管线；确认依赖、版本及安装状态后检查可用资源。
4. 通过 Skill 或 HTTP API 提交 JSON input，在“任务”中查看生成进度和执行结果。网格、列表和详情会在有任务运行时约每 2 秒刷新。ComfyUI 上报步数时显示当前工作流节点、步数与百分比，不代表整单完成度；旧版 Client 或不支持进度的节点只显示可确认的阶段。API 见 [任务查询](server/README.md#5-提交任务)。

同一个 server 上的所有 client 共用一个 client token。完整配置、示例和 API 见 [server/README.md](server/README.md)；client 配置字段见 [client/README.md](client/README.md)。

## 当前 Provider 状态

- **ComfyUI**：中心目录提供图像、3D 和音频管线。Client 负责节点与模型校验、健康检查、提交、历史轮询、取消确认和产物回传。音效示例见 [tools/sfx/](tools/sfx/README.md)。[配音示例](skills/mahoujin/references/comfyui.md#千问音色设计--flac)支持从零设计音色或用授权录音复现音色。任务 input 可以带参考图或参考音频（`data:<mime>;base64,...` 或 `POST /api/v1/files` 返回的 `file:<id>`），调度到节点后自动上传到该节点 ComfyUI 的 `input/` 目录。

## 验证

```powershell
cd contracts
go test ./...

cd ../logging
go test ./...

cd ../server
go test ./...

cd ../client
go test ./...

cd ../web
npm test
npm run build
```
