# 局域网资源包部署

首次装机、从 GitHub / Hugging Face 下载、由 Server 缓存和分发，请使用[中心资源目录](server-catalog.md)。该模式不依赖其他 Client，直传只作加速。

本文描述兼容的**显式 Client 来源模式**：在一台机器维护正式管线，从 Web 选择目标机器复制。Server 保存部署计划、发放短期授权、等待在途任务结束；目标直接从源 Client 拉取管线 JSON、模型和共享素材。显式选 Client 时不经过 Server 缓存，两端都要在线，部署成功后目标不再依赖源机。

## 1. 准备

- 先升级 Server 和 Web，再升级涉及的 Client。不开启 `resources.sync` 时不共享、不接收，原心跳仍可使用。不同机器使用不同 `client_id`、`host_id`，例如 `gpu-a` 和 `gpu-b`。
- 两台机器都要有兼容的 ComfyUI、Python 环境和自定义节点。每个 Client 可选择一个启用的本机回环 `comfyui` 资源，关闭 `auto_pipelines`，不能配置 `comfy_api_key_env`。可继续使用[本机自动启动](../client/README.md#随-client-启动本机资源)。只分发正式文件管线和显式列出的资源，不分发插件代码、可执行文件、密钥、启动脚本或任务历史。
- 从目标机到源机的 worker 端口（默认 TCP 9100）必须可达，Server 也要能访问两端 worker。无需开放 ComfyUI 8188。如果多网卡选错地址，在源机配置 `advertise_url = "http://192.168.1.20:9100"`。直传仅接受带端口的私网、组网 `100.64.0.0/10` 或回环 IP，不接受域名、重定向或 HTTP 代理。回环只用于同机测试。请同步两机时钟。
- 在两台机器各自的进程环境设置相同的独立随机密钥 `MAHOUJIN_SYNC_KEY`（至少 32 字节）。可以在可信终端执行一次 `python -c "import secrets; print(secrets.token_hex(32))"`，通过安全渠道交给两台机器，不要写进 TOML、仓库或聊天。它不是管理 token 或 `client_token`，Server 不需要这个密钥。已有 Client token 仍用于心跳。
- 仅在互相信任且允许共享这些模型和素材的机器上启用。共享密钥用于验证清单和按文件授权，**不加密 HTTP 内容，也不隔离同一密钥组的恶意成员**。共享密钥持有者属于同一信任域；`accept_from` 是本机来源白名单，不是独立的机器身份证书。不可信网络使用加密组网或 HTTPS。防火墙只对可信网段开放 worker。

## 2. 源 Client

已使用示例四条管线的机器：将 [lan-source.toml](../client/examples/comfyui/lan-source.toml) 中从 `[resources.sync]` 开始的部分放在该 `[[resources]]` 的末尾，修改 `root`。示例按 Qwen、TRELLIS.2、Stable Audio 分为三个包，两个 3D 档位共用一个包。不要重复声明已有资源。

自定义示例（管线名和文件需实际存在）：

```toml
[[resources]]
id = 'comfyui-main'
provider = 'comfyui'
base_url = 'http://127.0.0.1:8188'
pipeline_files = ['pipelines/my-image.pipeline.json']
auto_pipelines = false

[resources.sync]
root = 'D:\Tools\ComfyUI\ComfyUI'
key_env = 'MAHOUJIN_SYNC_KEY'

[[resources.sync.bundles]]
name = 'studio-image'
version = '1.0.0'
pipelines = ['my-image']
files = ['models/checkpoints/studio.safetensors', 'input/shared/palette.png']
```

- `root` 指向包含 `models/`、`input/` 的本机目录；相对路径按 TOML 所在目录解析。必须存在并可写。`pipelines` 引用本资源已声明的**管线名**，不是文件路径。模型依赖由维护者显式列出，不会递归共享整个模型库。
- `files` 使用 `/` 分隔的相对路径。模型允许 `models/` 下 checkpoints、diffusion_models、unet、vae、clip、clip_vision、text_encoders、loras、controlnet、background_removal、embeddings、upscale_models 目录内的 `.safetensors` / `.gguf`。素材只允许 `input/shared/` 内的 `.png`、`.jpg`、`.jpeg`、`.webp`、`.wav`、`.mp3`、`.flac`、`.ogg`。工作流读取固定素材时用 `shared/palette.png` 这样的 ComfyUI 输入相对路径。不要放私密输入。禁止链接、隐藏路径、绝对路径和上级目录。
- 重启源 Client 后后台建立索引，首次会顺序读取所有声明文件，后续按路径、大小、修改时间复用缓存。内容变化后更新 `version` 并重启源端。索引失败的包不会提供下载。不要在传输期间修改源文件。

## 3. 目标 Client

在目标自己的 TOML 中设置 Server 地址、token 和身份。已有 ComfyUI 资源则合并字段，不复制源机配置。例：

```toml
[[resources]]
id = 'comfyui-main'
provider = 'comfyui'
base_url = 'http://127.0.0.1:8188'
pipeline_files = []
auto_pipelines = false

[resources.sync]
root = 'E:\ComfyUI_windows_portable\ComfyUI'
key_env = 'MAHOUJIN_SYNC_KEY'
accept_from = ['gpu-a']  # 源 Client 的 client_id，不是 host_id 或资源 ID
```

目标无需预先复制管线和模型。目标重启后会重新核对已装文件和 ComfyUI 节点，检查通过前该资源不接单。也可以保留其他本机 `pipeline_files`，但不能与要安装的管线重名。目标可同时声明自己的共享包，接收到的文件不会自动对其他机器开放。`--once` 不参与直传。

## 4. 部署、验证与回退

1. 正常启动两台 Client。进入 Web「客户端」，在**目标卡片**选择来源、勾选资源包、确认部署。若有多个在线来源，也可由 Server 按 `accept_from` 的顺序选择能提供全部所选版本的第一个在线源，并在本次部署中固定来源。勾选多个包会合并相同路径的依赖。显示的是文件总量，实际传输量取决于目标上已有的文件。每个目标一次只能有一个部署计划。
2. 目标校验清单及本地文件、检查磁盘空间，分段下载缺失内容。同路径同内容复用，同路径不同内容报错，不覆盖现有文件。传输中断可以从 `.part` 续传；失败或取消后重新选择同一版本即可复用。源离线时等待原版本重新上线，不跟随新版本。计划和最后状态保存在 Server 的 SQLite 中。
3. SHA-256 校验通过后才把完整文件放到最终位置（需要同卷且支持硬链接，如 NTFS、ext4）。检查本机 `/object_info` 中的节点和常用加载器选项，不提交推理。若缺少插件或 ComfyUI 未识别新增模型，补齐环境，必要时手动重启 ComfyUI 后重试。不会强杀已有服务。
4. 下载期间原资源继续接单。激活前 Server 暂停该 Client 的新任务，确认没有在途任务、保留槽位和主机锁后，热切换 worker 并重新发布。检查中心管线的在线资源数和发布冲突，按需提交小任务验收。相同管线名需保持定义和说明一致；已有多台机器发布旧版时，请用新管线名并行升级，或等旧任务结束后撤回旧版，见[共享规则](../contracts/pipelines.md#本地和多机共享)。
5. 激活前可取消，下一轮心跳生效。未激活的失败计划不会替换管线，已验证的模型和暂存文件保留以供重试，不会自动删除用户文件。配置与已安装管线分离：状态在 `<root>/.mahoujin/<client_id>/<resource_id>/`。如需回退，等任务完成、停止目标 Client，备份 `active.json`，用 `previous.json` 恢复该文件后重启。首次安装可移出 `active.json` 退回仅本机配置。更换共享密钥或移除受信任来源前也需先处理旧清单；签名错误、文件被删或被替换时拒绝加载。停机后可清理不再需要的 `.part`，移除 `index.json` 可强制重新校验。

## 管理 API

沿用管理 API 的鉴权。`GET /api/v1/clients` 返回 `sync.offers`、`sync.acceptFrom`、`sync.installed` 和最新的 `deployment`。取源 `offers[].id`（清单内容摘要，不是包名）发起部署：

```http
POST /api/v1/deployments
Content-Type: application/json

{"source":"gpu-a","target":"gpu-b","bundles":["<offers[0].id>"]}
```

省略 `source` 或传空字符串表示自动选源。目标打开 `accept_server` 时会优先匹配中心目录，指定具体 Client ID 时只使用所选节点。`202` 返回选定来源、计划和部署 ID。`POST /api/v1/deployments/{id}/cancel` 取消，已经进入 `activating` 或终态返回 `409`。状态 `queued → checking → downloading → verifying → draining → activating → complete`，也可结束于 `failed` 或 `cancelled`。`done` 含复用字节，`reused` 含续传前已有的分片，`total` 不含小型管线定义。
