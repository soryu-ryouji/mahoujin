# Mahoujin Server

Go 实现的中心调度器。生成资源由各机器的 `mahoujin-client` 配置并上报，server 只负责调度、调用 client、保存产物。普通提交客户端只需 HTTP，不需要安装本项目组件。

## 运行配置

最简单的方式是使用 TOML 配置文件。运行子命令生成到指定路径：

```powershell
./mahoujin.exe init-config ./mahoujin.toml
```

生成内容：

```toml
host = "127.0.0.1"
port = 8080
token = "替换为管理 token"
client_token = "替换为节点 token"
data_dir = "./data"
```

```powershell
./mahoujin.exe --config ./mahoujin.toml
```

配置文件就叫 `mahoujin.toml` 且位于当前目录或程序目录时，可以省略 `--config`。优先级：**命令行 > 环境变量 > 配置文件 > 默认值**。配置文件里的地址和 token 已经够用时，不需要再传 `--host`、`--port`、`--token`、`--client-token`。`data_dir`、`database`、`web_dir` 的相对路径按配置文件所在目录解析；用环境变量覆盖时按当前工作目录解析。

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `MAHOUJIN_CONFIG` | 当前目录或程序目录的 `mahoujin.toml` | TOML 配置文件路径 |
| `MAHOUJIN_ADDR` | `127.0.0.1:8080` | HTTP 监听地址；非回环地址必须配置 token |
| `MAHOUJIN_API_TOKEN` | 空 | 管理 API Bearer token；空值仅允许回环监听 |
| `MAHOUJIN_CLIENT_TOKEN` | 空 | client 心跳与 agent 访问专用 token；空值关闭心跳接口，调度器不会获得资源 |
| `MAHOUJIN_DATA_DIR` | `./data` | SQLite、生成产物和主机锁数据目录 |
| `MAHOUJIN_DATABASE` | `<data>/mahoujin.db` | 可选的独立 SQLite 路径 |
| `MAHOUJIN_WEB_DIR` | 程序旁的 `web/` | 可选的 Vue `dist` 目录；未设置时自动加载包含 `index.html` 的程序旁 `web/`，没有则不托管前端 |

`--host` 和 `--port` 分别覆盖配置文件和 `MAHOUJIN_ADDR` 中的主机和端口；优先级是 命令行 > 环境变量 > 配置文件 > 默认值。未提供时默认 `127.0.0.1:8080`，支持 IPv4、主机名和 IPv6，例如 `--host ::1 --port 8080`。`--token` 覆盖 `MAHOUJIN_API_TOKEN` 和配置文件的 `token`，`--client-token` 同理。

只运行一个 Server 实例。当前没有多 Server lease/fencing，不支持多个实例共享同一数据库。

```powershell
go build -o mahoujin.exe ./cmd/server
Push-Location ../client
go build -o mahoujin-client.exe ./cmd/mahoujin-client
Pop-Location

$env:MAHOUJIN_WEB_DIR = '../web/dist'
./mahoujin.exe --config ./mahoujin.toml
```

开发构建时 `web/dist` 在 `server/` 的上一级，所以用环境变量指一下；发布产物里 `web/` 在程序旁边，会自动加载。命令行中的 token 可能留在终端历史或被进程查看工具看到，共享机器上建议改用 `MAHOUJIN_API_TOKEN`。HTTP 默认不加密，跨不可信网络时使用 HTTPS 反向代理或加密组网，不要只依赖 token。

`client token` 同时用于心跳和 server 调用 client agent，必须与每台 `mahoujin-client` 的 `token` 一致。所有 client 共用一个 token；需要区分权限时部署在多套独立实例中。

## 资源模型

节点（生成资源）不再由 server 手工注册：

1. 每台机器的 `mahoujin-client` 在配置文件中声明 `resources`；ComfyUI 资源只需要 `provider` 和 `baseUrl`。
2. client 每次心跳把完整资源列表连同 `agentUrl`、`autoPipelines` 上报给 server。
3. server 用 `clientId + resourceId` 派生稳定节点 ID，节点 `baseUrl` 指向 client 的 agent 转发地址。
4. 资源首次上线时，server 读取 ComfyUI 已保存的 workflow，把可执行的 **API Format** workflow 导入为管线并自动关联到该资源；之后每 5 分钟同步一次，也可手动触发 `POST /api/v1/nodes/{id}/discover`。YuE2 资源首次心跳时自动创建默认管线 `yue2-song` 并关联。
5. `pipelines` 仍然可用：显式列表默认关闭自动发现（保持旧行为），显式设置 `autoPipelines: true` 时手动与自动管线取并集。
6. 健康检查、workflow 发现、提交、轮询、取消、产物下载都由 server 通过 agent 调用资源完成。
7. 资源从心跳中消失时立即移除；client 超过 30 秒无心跳时移除其全部资源。仍有运行中任务的资源先停用并标记离线，任务结束后清理。
8. Server 按 `clientId` 在内存中保留最近一次心跳快照。Web 的“客户端”页据此展示在线数、每个客户端的资源/管线数量和 GPU 占用；心跳过期后标记离线，停止超过 5 分钟的记录自动移除。没有声明资源的 client 也会显示。

旧版本通过 `POST /api/v1/nodes` 手工注册的节点会在启动迁移时停用；没有运行中任务的直接删除。该 API 已移除。

## 首次配置

### 1. 创建 ComfyUI 管线

`examples/comfyui-txt2img.pipeline.json` 是完整创建请求。workflow 必须是 ComfyUI 页面导出的 **API Format**，不是普通界面导出的 JSON。

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/pipelines' `
  -H 'Authorization: Bearer 你的token' `
  -H 'Content-Type: application/json' `
  --data-binary '@examples/comfyui-txt2img.pipeline.json'
```

模板规则：

- 字符串精确等于 `"{{seed}}"`：用 input 中同名值替换，并保留数字、布尔、对象等 JSON 类型。
- `"prefix {{prompt}}"`：执行文本插值，只接受字符串、数字或布尔值。
- 缺少参数会在提交远端前失败。
- 大整数通过 `json.Number` 处理，不会先转为 float64，适用于 ComfyUI 64 位 seed。
- 管线的 `name`、`kind`、`provider` 创建后不可修改；需要变更时新建管线。

`provider` 指定生成服务，`kind` 描述主要产物。ComfyUI 支持 `image`、`3d` 和 `audio`。手动创建时按实际输出选择类型，自定义输出节点无需在内置名单中。自动发现按以下优先级推断：

1. `3d`：含 `Save3DAdvanced`、`SaveGLB`、`SaveGaussianSplat`、`SavePointCloud`、`Preview3D` 等 3D 输出节点。产物来自 history 的 `outputs.*.3d[]`，`.glb` 的 MIME 为 `model/gltf-binary`。
2. `audio`：含 `SaveAudio`、`SaveAudioMP3`、`SaveAudioOpus` 或 `SaveAudioAdvanced`。产物来自 `outputs.*.audio[]`，`.mp3` 的 MIME 为 `audio/mpeg`，可在控制台播放和下载。
3. `image`：未识别出上述节点时的默认类型。

例如手动创建音效管线时，选择 ComfyUI / 音频，把 [Stable Audio 示例](../tools/sfx/comfyui-stable-audio-sfx.workflow.json) 的整个 JSON 对象作为 `config.workflow`，并在目标 client 的 `pipelines` 中声明管线名。模型和测试输入见 [音效说明](../tools/sfx/README.md)。

### 2. 在目标机器配置 client 资源

把 `mahoujin-client` 和一份 `mahoujin-client.toml` 复制到生成机器。完整字段见 [client/README.md](../client/README.md)，最小示例：

```toml
server_url = "http://192.168.0.10:8080"
token = "节点 token"

[[resources]]
id = "comfyui-main"
provider = "comfyui"
base_url = "http://127.0.0.1:8188"
```

```powershell
./mahoujin-client.exe --config ./mahoujin-client.toml
```

推荐每台机器只运行一个 client，用 `[[resources]]` 声明该机的多个生成服务。同一台机器上起多个 client 只用于独立进程生命周期的特殊场景，必须让它们共用 `host_id`；不要用多个 client 来增加 GPU 并行度，调度器仍按 `host_id` 串行。

`client_id`、`host_id`、`listen`、`advertise_url`、`nvidia_smi`、`interval` 都可以省略。`client_id` 是 client 进程标识，用于派生节点 ID；`host_id` 是物理主机身份，用于 GPU 互斥，默认都是主机名，不是 IP 或端口。同一电脑上的所有 GPU 重任务服务必须共用同一个 `host_id`，不同电脑必须使用不同值；只跑一个 client 时两者可以都省略。

ComfyUI 资源的 `pipelines` 可以省略：server 会在资源首次上线时自动发现并关联可执行 workflow。需要手动控制时再写 `pipelines`，显式列表默认关闭自动发现；显式 `auto_pipelines = true` 可与自动发现共存。只有 API Format workflow 能被导入，UI Format 需要在 ComfyUI 页面重新导出。发现失败会记录到资源的 `discoveryError`，不删除上一次成功发现的管线；每 5 分钟重试。

YuE2 资源同样可以省略 `pipelines`。它没有 workflow 文件，server 在首次心跳自动创建 `yue2-song`（`kind = "audio"`、`provider = "yue2"`）并关联；多台 YuE2 节点共用这个名字。显式写 `pipelines` 仍可手动控制。

`agentUrl` 必须能被 server 访问。client 默认监听 `0.0.0.0:9100`，留空 `advertise_url` 时会根据 `listen` 与 server 地址推断本机出口 IP；跨网段或 NAT 环境请显式填写。防火墙需要放行该端口。

### 3. 确认客户端与资源上线

```powershell
curl.exe 'http://127.0.0.1:8080/api/v1/clients' -H 'Authorization: Bearer 你的token'
curl.exe 'http://127.0.0.1:8080/api/v1/nodes' -H 'Authorization: Bearer 你的token'
```

Web 控制台的“客户端”页按 `clientId` 显示在线数、资源数、管线数和 GPU 利用率/显存占用；即使一个资源都没声明，只要心跳正常也会出现在这里。`GET /api/v1/clients` 返回同样的数据。

client 启动后资源最多一个探测周期（10 秒）内变为 `online`。`localUrl` 是 client 本机地址，`agentUrl` 是 server 转发地址；`lastHeartbeatAt` 用于判断上报是否新鲜。停止 client 后资源会自动消失，无需手工删除。

`GET /api/v1/nodes` 中与自动发现相关的字段：

- `autoPipelines`：该资源是否启用自动管线（ComfyUI 导入 workflow，YuE2 创建默认 `yue2-song`）。
- `pipelines`：当前可调度的并集（手动 + 自动）。
- `manualPipelines`、`discoveredPipelines`：手动声明和自动注册的两部分。
- `lastDiscoveryAttemptAt`、`lastDiscoveredAt`、`discoveryError`：最近一次发现尝试、最近一次成功和错误信息。

### 4. 发现模型并同步 workflow（自动或手动）

启用自动发现的 ComfyUI 资源会在首次心跳和之后每 5 分钟自动执行一次；也可以对单个资源手动触发：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/nodes/node_xxx/discover' `
  -H 'Authorization: Bearer 你的token'
```

YuE2 资源在首次心跳时同步注册默认管线 `yue2-song`，不访问远端；同一个 `POST /discover` 可以用来补建或重新关联。响应里的 `pipeline` 是实际使用的管线，`status` 为 `imported` 或 `existing`。

ComfyUI 的发现操作通过 agent 访问 `/object_info`，并读取 `workflows/` 中保存的 JSON workflow。响应包含：

- `models`：按 `kind` 分类的模型名称，以及对应的 `nodeTypes`、`inputNames`，便于确定 checkpoint、LoRA、VAE 等参数值。
- `workflows`：远端路径、格式、是否可执行、导入状态和对应的 Mahoujin 管线名称。
- `imported`、`updated`、`existing`：本次新建、更新和未变化的管线数量。
- `warnings`：旧版 ComfyUI 没有 workflow 管理接口、个别文件读取失败，以及自动发现未启用时“管线已导入但未参与调度”等非致命问题。

只有 **API Format** workflow 会自动导入。页面保存的 UI Format 会标记为 `unsupported`，需要在 ComfyUI 页面通过“导出 API Format”获得可执行 JSON。导入配置记录来源节点和路径；再次发现会更新同一来源的管线，不覆盖手工管线，也不会因远端文件消失而删除管线。

### UI Format 转换预览

Server 不会在发现阶段自动把 UI Format 变成可调度管线，避免对复杂 workflow 误转换。需要转换时使用预览工具：

```powershell
cd server
go run ./cmd/workflow-convert `
  --input .\ui-workflow.json `
  --comfy-url http://127.0.0.1:8188 `
  --output .\api-workflow.json
```

- 工具读取 ComfyUI 的 `/object_info` 过滤前端专用字段，支持新版 UI 的 `widgets_values_named`、`Reroute` 和 `PrimitiveNode`；旧版 UI 缺少 `widgets_values_named` 时会报错，请直接导出 API Format。
- `mute`/`bypass` 节点会直接报错，不会生成可能错误的执行图。
- `--expected another-api.json` 可以和已有 API Format 文件逐字段对比，输出 `match` 或具体差异路径。
- 转换结果确认无误后，保存到 ComfyUI 的 `user/default/workflows/`，下次发现会作为 API Format 自动导入。

### AI/脚本写入 workflow

AI 可以通过 Server 把 API Format workflow 写进 Client 的 ComfyUI workflows 目录，不需要直接访问 Client 文件系统：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/nodes/node_xxx/workflows' `
  -H 'Authorization: Bearer 你的token' `
  -H 'Content-Type: application/json' `
  --data-binary '@ai-workflow.json'
```

请求体：

```json
{
  "name": "ai-qwen-v1",
  "overwrite": false,
  "discover": true,
  "workflow": {
    "1": {
      "class_type": "CheckpointLoaderSimple",
      "inputs": { "ckpt_name": "model.safetensors" }
    }
  }
}
```

- `name` 只能包含字母、数字、点、下划线和连字符，会自动补 `.json`。
- `overwrite` 默认 `false`；同名文件已存在返回 `409`，确认覆盖时传 `true`。
- `discover` 默认 `true`：写入后立即执行发现，成功时响应里的 `workflow.pipeline` 就是新管线名；传 `false` 时只写文件，等待下一次自动发现。
- Server 通过 client agent 写入，限制 4 MiB，只允许 ComfyUI 资源。
- workflow 可以用 `{{prompt}}`、`{{seed}}` 等占位符，导入后 AI 就能通过 `POST /api/v1/jobs` 传参。

注意：workflow 会执行 ComfyUI 的节点图，自定义节点可能读写文件或访问网络。这个接口只应开放给可信的 AI/脚本，并使用管理 token；不要把它当成无副作用的 JSON 上传。

自动导入的管线沿用现有模板规则：workflow 中的 `{{name}}` 字符串会从任务 input 的同名字段取值；没有占位符的 workflow 可以用空 input 直接运行。具体输入契约由 workflow 里的占位符决定。**自动发现的管线可在管线页编辑，但下次同步可能用源文件覆盖配置并重置描述。** 要长期保留修改，请更新生成机上的源文件，或另建不同名称的手动管线（只复制 `workflow`，不复制 `source`），并在 client 的 `pipelines` 中声明新名称。

发现成功后，server 会把本次可执行的管线写入该资源的 `discoveredPipelines` 并自动参与调度，不需要再改 client 配置。自动发现未启用时仍保持旧行为：只导入管线，`discoveredPipelines` 不参与调度，需要在 `pipelines` 中显式声明或设置 `autoPipelines: true`。

自动发现的管线按资源来源关联：同一个 workflow 在不同机器上会各自导入，名称冲突时带哈希后缀。如果希望多台机器共用同一个管线名称并都能被调度，在这些机器的 client 配置里把同一个管线名写进 `pipelines` 即可；这不影响自动发现的其他管线。

### 5. 提交任务

修改 `examples/comfyui-txt2img.job.json` 中的 checkpoint 和参数，然后执行：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/jobs' `
  -H 'Authorization: Bearer 你的token' `
  -H 'Idempotency-Key: dsh-project-a-0001' `
  -H 'Content-Type: application/json' `
  --data-binary '@examples/comfyui-txt2img.job.json'
```

新任务返回 HTTP `202`。使用相同幂等键和相同语义 JSON 重试返回原任务及 HTTP `200`，不会重复生成。对象键顺序和空白不影响幂等比较；同一键对应不同参数返回 `409`。

```powershell
curl.exe 'http://127.0.0.1:8080/api/v1/jobs/job_xxx' -H 'Authorization: Bearer 你的token'
```

任务成功后，响应的 `artifacts[]` 包含鉴权下载地址。文件已经集中保存到 Server，原 ComfyUI 资源离线也不影响下载。

任务 input 支持可选的 `title`：用于 Dashboard 标题和产物下载文件名。ComfyUI 管线会把它当作普通模板变量；YuE2 Provider 会在提交前移除，不会发给 yue-server。省略时产物沿用 Provider 的原始文件名。

## HTTP API

除 `GET /api/v1/health` 外，均需 `Authorization: Bearer <token>`，也支持 `X-API-Key`。client 心跳与 agent 转发使用独立的 `client-token`。

| 方法与路径 | 用途 |
|---|---|
| `GET /api/v1/summary` | 客户端、节点、主机和任务统计 |
| `GET /api/v1/clients` | 客户端列表：在线状态、资源/管线数量、GPU 占用、资源明细 |
| `GET /api/v1/nodes` | 资源列表 |
| `POST /api/v1/nodes/{id}/check` | 立即通过 client agent 健康检查并返回最新资源 |
| `POST /api/v1/nodes/{id}/discover` | 立即通过 client agent 发现 ComfyUI 模型、硬件与 workflow，导入并关联可执行管线 |
| `POST /api/v1/nodes/{id}/workflows` | 通过 agent 把 API Format workflow 写入 Client 的 ComfyUI workflows 目录，可选立即发现导入 |
| `GET /api/v1/nodes/{id}/monitor` | 获取该资源所属 clientId 最近一次 GPU 监控快照 |
| `POST /api/v1/client/heartbeat` | client 上报 GPU 与资源，仅接受 client token；启用 autoPipelines 的资源会触发后台发现 |
| `POST /api/v1/hosts/{hostId}/unblock` | 实际确认该物理机所有生成服务空闲后解锁 |
| `GET /api/v1/pipelines` | 管线列表 |
| `POST /api/v1/pipelines` | 创建管线 |
| `PUT /api/v1/pipelines/{name}` | 更新描述和 config；body 可省略 name |
| `DELETE /api/v1/pipelines/{name}` | 删除未被资源或历史任务引用的管线 |
| `POST /api/v1/jobs` | 创建任务，必须携带 `Idempotency-Key` |
| `GET /api/v1/jobs?status=queued&limit=100` | 查询任务，limit 为 1-500 |
| `GET /api/v1/jobs/{id}` | 任务详情及产物 |
| `POST /api/v1/jobs/{id}/cancel` | 取消排队或运行任务 |
| `GET /api/v1/artifacts/{id}/content` | 下载产物，支持 Range |

错误格式：

```json
{
  "error": {
    "code": "validation",
    "message": "具体原因"
  }
}
```

## 任务与锁状态

任务状态为 `queued`、`running`、`succeeded`、`failed`、`cancelled`。

- 调度按提交时间先进先出，在支持该管线且空闲的资源中选择最久未分配者。
- SQLite 唯一索引与认领条件同时限制同一 `hostId` 只有一个运行任务。
- `maxAttempts` 为 1-5，默认 1。只有连接被拒绝等“确定未接受远端工作”的错误会重试；模板错误、HTTP 拒绝、响应丢失和超时不会盲目重试。
- 运行任务默认 30 分钟超时。超时或错误时，Provider 会尝试取消并确认远端离开队列。
- 提交响应丢失、远端取消失败等不确定状态会写入持久化 `host_blocks`，任务终结但主机继续拒绝派单。
- 取消未确认返回 HTTP `409 cancel_unconfirmed`。这不是继续派单的信号；检查实际机器后再解锁。
- 解锁后资源回到 `unknown`，等待下一次健康检查，不会立即假定在线。
- client 失联且资源有运行中任务时，资源被停用；任务继续等待到成功、失败或超时，不会因资源消失被自动重试。

ComfyUI 取消会先检查 `/queue`：仅删除目标 pending prompt；只有目标处于 running 时才调用实例级 `/interrupt`。Submit 与 Cancel 在同一实例上互斥，避免中心自身的新任务被旧取消操作误伤。这些请求都经过 client agent。

## 恢复与产物

- 已保存 `remoteJobId` 的正常运行任务在 Server 重启后继续轮询。
- ComfyUI 返回 `prompt_id` 和非空 `node_errors` 时，其他子图可能已入队。Server 一起保存编号和失败原因，尝试取消该任务，确认离队后才放行同机任务。清理中重启会继续取消，不会把部分产物当作成功结果；无法确认离队则锁定主机。
- 已提交但编号未知的运行任务会失败并锁定主机，避免重复生成。
- 产物按 job ID 和完整远端引用生成确定性 ID；恢复时复用已下载文件，不重复入库。
- 单个产物上限 512 MiB，单任务最多 64 个产物。
- 运行中的资源不会被心跳更新删除或改写路由；健康探测回写会核对旧地址，过期结果会被丢弃。

## 旧版数据迁移

启动时：

- 旧版手工节点（没有 `clientId`）被置为停用；没有运行中任务的直接删除。仍有运行中任务的节点保留到下次重启。
- 原有管线、任务、产物、主机锁保持不变。

## YuE2 接入

YuE2 仅支持 `kind = "audio"`。Server 经 client agent 访问 `/health`、`/synth` 和 `/job`，完成健康检查、提交、轮询、取消及产物下载。管线 `config` 保存默认参数，任务 `input` 覆盖同名参数。歌曲管线 `yue2-song` 使用 `style`、`lyrics`、`duration` 等字段，不能直接替换为音效工作流。详见 [YuE2 输入说明](../skills/mahoujin/references/yue2.md)。

## 测试

```powershell
go test ./...
go test -race ./...
```

Windows 下 `-race` 需要启用 CGO 并安装 C 编译器（例如 GCC/MinGW）；纯 Go SQLite 驱动本身不需要 CGO，正常构建和测试不受影响。

测试包含同机串行、多机并行、重复恢复、提交不确定隔离、取消失败隔离、ComfyUI 协议、历史错误、模板大整数、API 幂等、心跳资源注册/移除、client 失联清理、自动发现管线关联与心跳触发，以及经 client agent 的任务全链路（含鉴权与产物回传）。
