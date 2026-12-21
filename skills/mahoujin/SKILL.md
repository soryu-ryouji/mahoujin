---
name: mahoujin
description: 通过 Mahoujin 中心 HTTP API 使用多机 GPU 资源，发现图像/3D/音频管线，提交 ComfyUI 或 HTTP Job 任务，等待结果、取消任务并下载产物。用户要求用 Mahoujin 生图、生成 3D 模型、生成音效、查看节点或 GPU、排查任务、批量生成时使用。不需要 MCP；不要绕过中心 Server 直接访问生成节点。
---

# Mahoujin

Mahoujin 是中心调度器。AI 只连接 Mahoujin Server，不直接调用生成机上的 ComfyUI，也不处理其私有响应格式。

## 准备连接

需要管理员提供 Server URL 和管理 API token，并放入环境变量：

```powershell
$env:MAHOUJIN_URL = 'http://中心服务器IP:8080'
$env:MAHOUJIN_API_TOKEN = '管理 API token'
```

Linux/macOS 使用 `export MAHOUJIN_URL=...` 和 `export MAHOUJIN_API_TOKEN=...`。

- token 是 `MAHOUJIN_API_TOKEN`，不是节点使用的 client token。
- 不要求用户在聊天中公开 token，不打印 token，不把 token 写进任务 JSON、日志或交付文件。
- 缺少地址或 token 时只询问连接配置，不要猜测地址。
- 本 Skill 的脚本需要 Python 3.9+，只使用标准库。没有 Python 时按 [HTTP API 参考](references/api.md) 直接调用。

## 首选工具

以下命令中的路径相对于本 Skill 目录；自定义 input 和输出路径相对于用户当前工作目录。

```bash
# 查看中心与 GPU 节点概况
python scripts/mahoujin.py summary
python scripts/mahoujin.py nodes

# 发现管线；3D 任务可加 --kind 3d，音频任务可加 --kind audio
python scripts/mahoujin.py pipelines

# 音效示例：先确认该工作流已安装、节点在线，按实际管线名提交
python scripts/mahoujin.py nodes --pipeline comfyui-stable-audio-sfx
python scripts/mahoujin.py generate \
  --pipeline comfyui-stable-audio-sfx \
  --input examples/comfyui-stable-audio-sfx.input.json \
  --output-dir ./mahoujin-output
```

所有命令输出 UTF-8 JSON；错误写 stderr 并返回非零状态。`generate` 成功时返回任务和本地下载文件列表。

## 3D 模型任务

3D 管线的 `kind` 是 `3d`，input 基本就是一张参考图加标题：

```bash
# 找 3D 管线，并确认有在线节点支持
python scripts/mahoujin.py pipelines --kind 3d
python scripts/mahoujin.py nodes --pipeline comfyui-trellis2-game-3d

# --image 会把本地图片转成 data URL；--title 决定产物文件名前缀
python scripts/mahoujin.py generate \
  --pipeline comfyui-trellis2-game-3d \
  --image ./reference.png \
  --title hero-axe \
  --output-dir ./mahoujin-output
```

- 产物里 `.glb` 是模型文件，同时会有若干张预览 PNG；全部下载再汇报。
- `--image`、`--audio` 和 `POST /api/v1/files` 单文件上限都是 16 MiB，过大时请先压缩。
- 管线名带 `game` 的是小游戏档（约 5 MB GLB），不带的是高模默认档（约 60 MB）。包体敏感时选游戏档；产物还可以再用 `tools/optimize-glb.ps1` 压到 0.4–0.8 MB。
- 3D 任务单机约 100–160 秒，不要因为 10 秒没结果就判定失败或重复提交。

## 后端和版本

运行 `python scripts/mahoujin.py providers` 查看后端与能力。`pipelines` 默认显示全部管线，可加 `--provider http-job`。遵循返回的 `inputSchema` 和 `outputs`。`submit` 和 `generate` 可用 `--revision <revision>` 固定查询到的管线版本，用 `--audio <文件> --audio-field <字段名>` 传参考音频。重试请保留完整原请求和幂等键。

Agent 只调用 Server。Client 决定可用管线、类型和权限，`nodes` 中的 `capability.target` 为 `host` 时同主机互斥，为 `slots` 时按资源并发。创建手动管线前确认已有 Client 声明该名称、类型和后端。写工作流前检查该资源的 `capability.workflowWrite`。涉及付费服务时先确认用户授权与数据去向。不要自行释放 `slotHeld` 名额或将某一管线的失败自动改投其他付费管线。

## 标准工作流程

1. **识别意图**：区分生成、状态查询、取消和管线管理。查询状态时不要创建任务。
2. **检查现状**：运行 `summary` 和 `pipelines`，再用 `nodes --pipeline <名称>` 确认有在线、启用且未锁定的支持节点。确认到这一步就够，不要按 GPU 占用、显存或忙碌程度去挑机器：节点由 Server 自己选，任务没空机时排队等。
3. **选择已存在的管线**：不要编造管线名称。找不到时报告缺少的管线；只有用户明确要求管理管线时才创建或修改。
4. **准备 input**：根据 [ComfyUI 输入规则](references/comfyui.md) 编写 JSON 对象。保留用户指定的风格、时长、尺寸、seed 等限制。
5. **提交一次**：默认 `maxAttempts = 1`。新任务使用新幂等键；网络重试必须沿用原键。
6. **等待结果**：提交后用脚本的 `wait` 或 `generate` 阻塞等待，脚本内部走服务端长轮询（`GET /api/v1/jobs/{id}?wait=5`）。不要自己写循环反复调 `get`——那会逐条消耗上下文，而且没有服务端队列等待这回事。脚本超时只代表本地等待超时，不代表远端失败或已取消。
7. **下载并汇报**：成功后保存所有产物，返回实际文件路径、任务 ID、节点和错误信息。失败时不要声称生成了文件。

## 分步操作

```bash
# 提交；记录返回的 job id 和 idempotencyKey
python scripts/mahoujin.py submit \
  --pipeline comfyui-stable-audio-sfx \
  --input examples/comfyui-stable-audio-sfx.input.json

# 查询与等待
python scripts/mahoujin.py get <job-id>
python scripts/mahoujin.py wait <job-id>

# 下载成功任务的全部产物
python scripts/mahoujin.py download <job-id> --output-dir ./mahoujin-output

# 查询任务列表
python scripts/mahoujin.py jobs --status running

# 仅在用户要求取消这个任务时执行
python scripts/mahoujin.py cancel <job-id>
```

`submit` 可用 `--idempotency-key` 指定原键。网络结果不确定时，使用该键重试或先查询任务列表，不要创建新键重复生成。

`wait` 会阻塞到终态或 `--timeout`（默认 1800 秒）；它自己轮询，不需要 AI 反复调 `get`。`generate` = `submit` + `wait` + `download`，一次调用拿到全部产物。手写 HTTP 时用 `GET /api/v1/jobs/{id}?wait=30` 让 Server 挂起等待（最长 60 秒）。

## 任务状态

- `queued`：等待资源。
- `running`：已分配到节点。
- `succeeded`：产物已由 Server 集中保存，可以下载。
- `failed`：读取 `error`，不要盲目重试。
- `cancelled`：任务已取消，不要下载或声称成功。

同一物理主机同时最多运行一个 GPU 重任务；不同主机可并行。可以连续提交到中心队列，但不要自行并发直连节点。主机 `blocked` 时不要自动解锁：必须实际确认该机的 所有 ComfyUI 实例和其他 GPU 任务均空闲，再由用户明确授权解锁。

## 边界

- 不自动取消他人的任务，不因本地等待超时自动取消任务。
- 不自动创建、修改或删除管线，不写入 ComfyUI workflow，除非用户明确要求进行管理操作。
- 不用管理 token 调用 Client 心跳或执行接口。
- 不下载到系统目录，不覆盖已有文件；确需覆盖时先取得用户同意并使用 `--force`。
- 不把示例里的模型名当作目标机真实模型；ComfyUI checkpoint 必须以节点实际安装为准。
- `kind=audio` 只代表音频产物。音效工作流不提供带歌词的完整歌曲生成，不要把旧管线的输入直接提交给音效工作流。

需要手写 HTTP、理解完整字段或处理错误时读取 [API 参考](references/api.md)。需要调整 ComfyUI 参数时读取 [ComfyUI 指南](references/comfyui.md)。
