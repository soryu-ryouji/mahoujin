# 从 GitHub、Hugging Face 和 PyPI 首次部署 ComfyUI

**Server 决定运行环境、插件、模型、管线和各自的版本。** Client 上线后先领取资源策略，等待管理员在 Web 分配管线。Server 按已确认的完整清单建立路由。目录里只声明依赖，不预先指定机器。

## 1. Server 配置

### 首次部署

在包含 `mahoujin.exe` 的发布目录执行。Windows 上新文件继承目录权限，初始化前请确保只有服务账号和管理员可以访问发布目录。初始化仅写入本地文件；检查会解析配置、验证密钥格式、资源依赖和工作流，创建必要的缓存目录，不会连接上游、打开数据库或监听端口。

```powershell
.\mahoujin.exe init-config --comfyui .
# 启动前按需裁剪 runtime.toml
.\mahoujin.exe --check-config
# 确认检查通过、磁盘空间及分发授权后再启动
.\mahoujin.exe
```

- [mahoujin.toml](../server/deploy/mahoujin.toml) 管理监听、日志、数据目录和 `runtime_file = 'runtime.toml'`。初始化会在本地副本追加独立随机的管理 `token` 和节点 `client_token`。默认监听所有 IPv4 网卡的 8080 端口，请限制在可信网络；仅本机使用时改为 `127.0.0.1`。
- [runtime.toml](../server/deploy/runtime.toml) 按运行时组织资源，目前支持 `[runtime.comfyui]`。在其下定义 `pipelines`、`entries` 和 `assets`。修改发布目录中的文件即可，不用重新编译，重启 Server 后生效。
- [assets/comfyui/](../server/deploy/assets/comfyui/) 相对于 `runtime.toml`，包含正式工作流 `pipelines/` 和校验表 `models.sha256`。Server 按清单的 `path` 分类保存运行时归档、插件、wheel 和模型，按 SHA-256 校验和去重。数据库及任务产物仍在 `data_dir`。
- `secrets/sync.key` 是同步密钥。目录 `key_env` 指定的环境变量非空时优先，否则读取 `key_file`（相对于目录 TOML，最多 4096 字节，去除首尾空白）。有效密钥至少 32 字节且不能复用 token。使用环境变量时可省略 `key_file`。
- `secrets/catalog.ed25519` 是目录签名私钥，`secrets/catalog.pub` 是对应的 Base64 公钥。限制主配置和 `secrets/` 的读取权限，安全备份；不要把整个目录交给 Client。[执行机只需节点 token、同步密钥及公钥](#2-client-配置)。

### 手动导入与下载目录

Server 和 Client 使用相同的资源相对路径。以默认配置为例：

```text
assets/comfyui/
  pipelines/                                # Server 工作流 JSON
  runtimes/comfyui-0.37.0.7z                # Server 只保存归档，Client 部署时解压
  plugins/ComfyUI-GGUF/plugin.zip
  plugins/ComfyUI-GGUF/gguf-0.19.0-py3-none-any.whl
  models/checkpoints/stable-audio-open-1.0.safetensors
  models/text_encoders/t5-base.safetensors
  models/diffusion_models/qwen_image_2.1-Q4_K.gguf
```

1. 在 Server 执行 `mahoujin --check-config` 创建清单所需的目录。这一步不下载，也不读取大文件校验内容。
2. 将已有文件放到 `assets/comfyui/<path>`。以 `runtime.toml` 的 `path` 为准，不一定与上游 URL 中的文件名相同。无需改名为哈希值。未声明的文件不会被扫描或分发。
3. 启动 Server。已存在且 SHA-256 匹配的文件会直接复用；同名但内容不符时保留原件，并在 Web 报告原因。请核对版本后移走冲突文件，或为不同版本指定不同路径。运行期间不要直接编辑已发布文件。

Server 在加载配置时检查资源路径、同目录的 `<文件名>.part` 和管线 JSON 路径，拒绝文件与目录重名、仅大小写不同的文件名，以及同一路径声明不同的 SHA-256。

- **续传**：已有 `.part` 会先校验，完整时无需联网即可发布。未完成时按 Range 续传，响应提前结束则保留已收到的分片。相同摘要的多个路径可以接续同一份分片，下载完成后仍校验整个文件。不要把其他文件硬链接为 `.part`，Server 会拒绝向共享文件追加数据。
- **去重与冲突**：Server 用硬链接发布已校验的文件，同一摘要的其他缺失路径不再重复下载。下载期间手动放入的同名文件也会校验：匹配则复用，不匹配则保留原件和已下载的分片。移走冲突文件后，Server 可在下次重试时直接发布已校验的分片。

请使用支持硬链接的文件系统（如 NTFS、ext4），将同一运行时的资源放在同一卷上。手动替换硬链接时应先移走旧文件，不要原地改写。Client 仍按摘要和部署授权下载，不能请求任意文件路径。

### 手工配置

Server 和 Client 只接受当前配置格式，未知字段会报错。运行时资源组必须位于 `runtime.comfyui` 下。

若已有 `MAHOUJIN_SYNC_KEY`，可省略 `key_file`。仅在尚无目录签名密钥且要分发 ComfyUI、插件或 wheel 时，才需要在仓库根目录手工创建私钥。目录签名和 Client 程序更新必须使用不同密钥。

```powershell
$key = Join-Path $HOME 'mahoujin-catalog.ed25519'
go -C client run ./cmd/client-release -init-catalog-key -key $key
```

将生成的私钥路径填到 `runtime.toml` **顶层**的 `signing_key_file`。相对路径按目录 TOML 所在目录解析。只把命令输出的 `server_public_key` 公钥交给执行机。省略签名私钥时可以分发模型和管线，不能分发可执行代码。不要将私钥提交到仓库、放入 Web 目录或复制给 Client。

在 `[runtime.comfyui]` 设置执行参数：每台 Client 上一个 ComfyUI 的 id、名称、端口、允许类型和上传策略。省略时默认使用下列值，`portable` 默认为空。

```toml
key_env = 'MAHOUJIN_SYNC_KEY'
# 改为刚生成的私钥的实际路径，只发模型和管线时可省略本行
signing_key_file = 'D:\Keys\mahoujin-catalog.ed25519'

[runtime.comfyui]
id = 'comfyui-main'
name = 'ComfyUI'
port = 8188                        # 仅 127.0.0.1，1024–65535
kinds = ['image', '3d', 'audio']
allow_file_upload = true
portable = 'runtimes/comfyui-0.37.0.7z'  # 与运行时包的 path 一致
```

该配置适用于接入该中心的 Client，不接受任意命令、URL、环境变量或本机绝对路径。修改后重启 Server，Client 在任务结束后重新握手。没有 `runtime_file` 时 Server 只接受监控。**启用前先删掉不需要的包**。Server 启动后即下载清单内全部文件，不是只下载分配给某一台机器的文件。内置目录按三组编写：`pipelines` 4 条、`entries` 7 个安装入口、`assets` 5 个基础资源（Windows NVIDIA 便携运行时、ComfyUI-GGUF 插件包和三个模型包）。仍只有 14 个上游文件和 4 份管线 JSON，Server 至少需要约 25.9 GiB，目标机器还需留出解压后的空间。先确认上游授权允许在你的机器间分发。

[完整清单](../server/deploy/runtime.toml)已列出 GitHub Release 及 10 个 Hugging Face 模型文件的版本化链接、安装路径与 SHA-256。下面是只安装一个模型的最小 `runtime.toml`，可以省略 `pipelines/`。

```toml
key_env = 'MAHOUJIN_SYNC_KEY'

[[runtime.comfyui.assets]]
name = 'audio-encoder'
version = '1.0.0'
[[runtime.comfyui.assets.files]]
url = 'https://huggingface.co/ComfyUI-Wiki/t5-base/resolve/3b4fe6ab1442ee7c2325de799d52608b74d287cd/t5-base.safetensors'
path = 'models/text_encoders/t5-base.safetensors'
sha256 = 'a90903540cc02cbeb7ff9f823f1a80eb778c7e22426a0e620b01c77a5ec8f5b4'
# token_env = 'HF_TOKEN'
```

目录按角色分三组，三组的 `name` 共用同一名称空间，`depends_on` 可按 `name` 引用任意一组：

- `[[runtime.comfyui.pipelines]]`：`name`、`version`、`file` 和可选的 `depends_on`。每个块声明一条 ComfyUI 管线；`file` 相对 `runtime.toml` 旁的 **`assets/comfyui/`**，Server 读取、校验、规范化后写入 manifest 的 `pipelines` 并分发，不扫描任意工作流目录。块的 `name` 是 bundle 名，JSON 内的 `name` 才是对外发布的管线名；两者可以不同。管线 JSON 的 `description` 必填（1–500 字），说明用途并供 Web 和 AI 选择管线；`alias` 可选（最多 80 字），是显示用别名（例如中文短名），缺省时界面显示 `name`。调用和提交任务始终使用 `name`。
- `[[runtime.comfyui.entries]]`：`name`、`version` 和非空 `depends_on`。只组合其他包，自身不含文件或管线，用于一次选中整套依赖。
- `[[runtime.comfyui.assets]]`：`name`、`version`、可选 `depends_on`、可选 `required_nodes` 和一个以上 `[[runtime.comfyui.assets.files]]`。它贡献要下载并安装到 Client 的文件：运行时、插件或模型。

`pipelines` 和 `entries` 不接受 `files`、`required_nodes` 等其它组字段；`assets` 也不发布管线。未知字段或放错组的字段会在加载时直接报错。目录不再识别旧的 `[[bundles]]` / `pipeline_files` 写法，不做兼容。

`depends_on` 可在 `pipelines`、`assets` 中使用（`entries` 必填），按 `name` 引用同一目录中任意一组的包，支持前向引用和多层依赖。

`[[runtime.comfyui.assets.files]]` 的字段：

- `url` 是上游文件链接，不是仓库主页、本机路径或 Client 地址。接受 HTTPS GitHub Release 下载、归档、文件 `blob` / `raw`、`raw.githubusercontent.com` 和 Hugging Face 模型仓库的 `resolve` / `blob` 链接。页面链接会转换为文件链接。Python wheel 只接受 PyPI 的 `https://files.pythonhosted.org/packages/.../<原文件名>.whl` 直链，不接受 `token_env`、查询参数或重定向。优先固定到版本或提交，不使用会过期的 CDN 签名 URL。修改清单后重启 Server。
- `sha256` 必填，64 位小写十六进制。GitHub Release API 可查看 `assets[].digest`；HF LFS 文件可查 `https://huggingface.co/api/models/<组织>/<仓库>?blobs=true` 中的 `siblings[].lfs.sha256`。普通 Git `blobId` 不是文件 SHA-256。也可用 `Get-FileHash -Algorithm SHA256` 核对可信本地副本。
- `path` 使用 `/`，同时相对于 Server 的 `assets/comfyui/` 和目标 Client 的 ComfyUI 数据目录（默认 `<client.root>/assets/comfyui/`）。同一路径不能声明不同摘要，也不能靠大小写区分两个文件。支持[允许的模型和输入目录](lan-deployment.md#2-可共享内容)及 `runtimes/<版本名>.7z`、`runtimes/<版本名>.zip` 和下文的 `plugins/`。文件按摘要在 Server 去重。Client 不覆盖同路径不同内容的文件。
- 上游鉴权只在对应文件声明 `token_env`，值是 Server 上的环境变量名，不是 token 字符串。不要在 URL 中嵌入凭据。跨站跳转不携带上游 Authorization。下载链接、上游凭据和 Server 文件系统路径不会发给 Client。

### 资源包依赖

在 Web「客户端」页点击「服务器资源」，可以查看执行配置和待就绪原因，按包名、管线或文件路径搜索已就绪的资源。这个窗口只用于查看，不会变更任何机器的分配。

点击目标客户端卡片上的「部署管理」。资源包按实际依赖分为含运行时的单条管线、使用已有环境的单条管线、多管线组合、基础资源。展开对应分组即可查看用途和版本。勾选后会列出自动包含的依赖、去重后的文件合计和根据已安装清单估算的复用量，不含管线 JSON。实际复用以 Client 校验为准。参见[四条管线选包对照表](../server/deploy/assets/comfyui/README.md#给在线-client-部署)。

例如，目录中已有 `comfyui-nvidia`、`comfyui-gguf` 和 `qwen-image-2.1-models`。在 `pipelines` 声明工作流并用 `depends_on` 指向模型包，在 `entries` 加一个首次装机入口。已有环境和插件的 Client 选 `qwen-image-2.1`，空白 Windows NVIDIA 机器选 `qwen-image-2.1-nvidia`：

```toml
[[runtime.comfyui.pipelines]]
name = 'qwen-image-2.1'
version = '1.0.0'
file = 'pipelines/image/qwen-image-2-1-t2i-gguf-prompt.pipeline.json'
depends_on = ['qwen-image-2.1-models']

[[runtime.comfyui.entries]]
name = 'qwen-image-2.1-nvidia'
version = '1.0.0'
depends_on = ['comfyui-nvidia', 'comfyui-gguf', 'qwen-image-2.1']
```

- 支持前向引用和多层依赖。未定义、重复或循环引用会在下载前报错。某项未缓存时，依赖它的包也不会开放部署。裁剪清单时请同步修改或移除引用这些包的组合包。
- Server 把依赖解析到具体的清单摘要，递归去重，统一检查签名信任状态、路径冲突、管线冲突和总量。Client 复核已安装的相同文件，不重新下载或覆盖。任一依赖未通过，整批不激活。
- 依赖版本变化会改变上层包的清单摘要，不会自动升级已经分配的计划。若更新共享依赖会破坏旧包的版本约束，请把受影响的上层包同时选上。旧版本停供导致计划等待时，取消后重新选择新版本。

在空白机器上只装一条 3D 管线时，选 `trellis2-game-nvidia`，自动带入运行时、`trellis2-game` 和 `trellis2-models`，不发布高精版。以后在同一机器选择 `trellis2-detail` 即可追加高精版，5 个共享模型不变时只需传新的管线 JSON。若要裁剪 Server 目录只提供游戏版，保留 `trellis2-game-nvidia`、`comfyui-nvidia`、`trellis2-game`、`trellis2-models` 这四段及其文件声明即可。

## 2. Client 配置

把 Server 的 `client_token` 填入 Client TOML 的 `token`，`server_url` 填 Server 实际地址，不能填 `0.0.0.0`。通过安全渠道将 `sync.key` 和 `catalog.pub` **这两个文件**放到执行机上仅当前用户可读的目录（下例为 `secrets/`）。若 Server 使用环境变量覆盖 `sync.key`，请改用实际的同步密钥。

```powershell
$env:MAHOUJIN_SYNC_KEY = (Get-Content -Raw .\secrets\sync.key).Trim()
$env:MAHOUJIN_SERVER_PUBLIC_KEY = (Get-Content -Raw .\secrets\catalog.pub).Trim()
.\mahoujin-client.exe --config .\mahoujin-client.toml
```

上述变量只对当前终端及其子进程有效。服务部署时在服务环境中设置。所有持有者属于同一信任域；HTTP 本身不加密，跨不可信网络请使用 HTTPS 或加密组网。

Client 保留连接地址 `server_url`、节点凭据 `token` 和稳定的身份。安装可执行代码时，把生成的 `server_public_key` 加入 [Client 配置](../client/mahoujin-client.example.toml)的 `[client]` 段，也可用环境变量 `MAHOUJIN_SERVER_PUBLIC_KEY`。每台执行机只需信任一次中心公钥。版本变化只改中心目录，无须逐台改配置。

**全新 Windows NVIDIA 机器**的默认目录布局如下。

```text
<client.root>/assets/comfyui/             # Client 自动创建
  runtimes/comfyui-0.37.0.7z             # 保留归档，用于校验及可选共享
  runtimes/comfyui-0.37.0/ComfyUI_windows_portable/
    python_embeded/python.exe
    ComfyUI/main.py
  models/                                # 模型跨运行时版本共用
  plugins/ComfyUI-GGUF/                   # 仅保留授权的 plugin.zip 和 wheel
  custom_nodes/ComfyUI-GGUF/             # 安装结果，依赖在其 .mahoujin-deps/ 下
  input/  output/  user/
  .mahoujin/                             # 激活记录、文件索引和下载分片
```

Server 从 `[[runtime.comfyui.assets.files]]` 的路径和 SHA-256 生成运行时与插件清单。Client 校验中心签名与文件摘要，仅在分配包含该运行时时启用固定启动器。运行时必须与 `runtime.comfyui.portable` 一致。Client 在隔离目录解压，拒绝路径越界、链接、超过 30 万项或总展开大小超过 64 GiB 的包，不覆盖已有安装。仅支持样例的 Windows 便携目录布局。内置启动器复核安装标记、`python_embeded/python.exe` 和 `ComfyUI/main.py`，固定 `--base-directory` 到本机数据根。

使用已有 ComfyUI 时，由外部管理该进程，端口须与中心策略相同。只选不含运行时的包，并在 Client 设置本机数据根。

```toml
[client]
comfyui_dir = 'D:\Tools\ComfyUI\ComfyUI'
# plugin_python = 'D:\Tools\ComfyUI\python_embeded\python.exe' # 仅在需要插件 wheel 时授权
```

`client.root` 默认是 Client TOML 所在目录。`client.comfyui_dir` 可直接指定外部 ComfyUI 数据目录，不会再追加 `assets/comfyui`。数据根与密钥环境变量使用默认值时可以省略 `[client]`。接收纯文件无需运行 ComfyUI；管线需通过 `/object_info` 检查。

## 3. 自动安装自定义节点和 Python 依赖

首次安装 Qwen 前先完成目录签名和公钥配置。等 Client 上线，打开它的「部署管理」，只勾选 `qwen-image-2.1-nvidia`。确认自动勾选的依赖和总大小后，点击部署。需要四条管线时选 `all-nvidia`，三套模型共用同一个运行时。

- `comfyui-gguf` 固定 `city96/ComfyUI-GGUF` 的提交 `373048b8`，补齐 `gguf==0.19.0`、`protobuf==6.33.5`。样例便携环境已提供 `sentencepiece`、NumPy、PyYAML、requests 和 tqdm。已有可用 `UnetLoaderGGUF` 时只选模型和管线，不重复装插件。TRELLIS.2 和 Stable Audio 样例不需要此插件。
- 在中心核对并锁定插件 ZIP 和每个 wheel 的来源及 SHA-256。执行机从分配的便携包推导解释器，外部环境使用本机 `client.plugin_python` 指定的 Python（须有 pip）。签名、文件名或摘要不匹配都会拒绝安装。
- 首次部署先展开运行时，再离线安装插件，最后通过内置启动器启动分配的便携版。**把需要的插件和运行时放在同一批**。不会强杀已经运行的 ComfyUI；若它没加载新节点，请在空闲时重启 ComfyUI 并在 Web 重试，下载和安装结果可复用。没有配置自动启动时需自行启动服务。
- Client 从 `/object_info` 检查 `required_nodes` 和管线用到的节点及模型选项。检查失败不会启用新管线。安装和激活是不同步骤：失败、取消或回退管线不会自动删除已落盘的插件。替换版本前先停服并备份，不要直接覆盖已有 `custom_nodes/<插件名>` 或 `plugins/<插件名>`。

### 添加其他插件

1. 参考 `[[runtime.comfyui.assets]]`，声明 `name`、`version`、`required_nodes = ['节点的 class_type']`。同一资源块中用 `[[runtime.comfyui.assets.files]]` 列出 `plugins/<插件名>/plugin.zip` 和每个 `plugins/<插件名>/<原文件名>.whl`。每个文件均需 `url` 和 `sha256`。GitHub 源码 ZIP 允许一层仓库顶层目录，插件根必须有 `__init__.py`。不接受链接、越界路径、自带 `prestartup_script.py` 或 `.mahoujin-*` 安装保留项。插件 ZIP 最多展开 1 GiB，每个插件的 wheel 合计最多展开 4 GiB。
2. 以目标平台、Python 版本和运行时已有包为基准，在隔离环境确认缺少的直接及间接依赖。可从 `https://pypi.org/pypi/<包名>/<版本>/json` 的 `urls[]` 核对 `filename`、`url`、`digests.sha256`。**不会自动解析远端 requirements、运行 install.py、从源码构建或联网补依赖**。没有兼容 wheel、需要额外启动脚本或自定义安装器的插件，请先手工准备环境。
3. 将插件、离线依赖和所需节点一起写入中心目录。Client 复核文件后用本机 Python 调用隔离模式的 pip，固定 `--no-index --no-deps --only-binary=:all: --require-hashes --target`，锁文件由 Client 生成。安装在暂存目录完成后再移入 `custom_nodes/`，不写入便携版 `site-packages`，不覆盖手工安装。固定的本地启动钩子将 `.mahoujin-deps` 追加到搜索路径，优先使用运行时已有包，不处理 `.pth`。**这是磁盘隔离，不是进程沙箱**：插件会在 ComfyUI 进程内运行，多插件的同名依赖可能冲突。只授权审查过的代码。

## 4. 操作与排查

- 资源部署使用心跳中的 `client_id` 和资源 ID，不按 IP 分配。每个 Client 应使用稳定且唯一的身份。离线节点不能新建部署，进行中的计划保留在 Server，同一 Client 重新上线后继续领取，不会转派给其他节点。失败或取消后需管理员明确重试。
- 在目标卡片的「部署管理」勾选已就绪的资源包并确认部署。关闭窗口不会取消已提交的部署；可重新打开查看进度或失败原因。Server 在 `assets/comfyui/` 下按 `path` 缓存并校验，支持上游 Range 续传和失败重试。已校验完成的包可独立部署。下载失败先看 Server 的上游 HTTP 状态、网络、磁盘和授权；校验失败不会发布。
- 可选加速：在已安装 Client 上设 `share_cache = true`，在目标的 `[client]` 加 `accept_from = ['gpu-a']`。Server 选择受信任且有同版本的在线副本，按部署授权；不可达或缺少分片时目标从 Server 补齐，混合下载校验失败则重新从 Server 下载。无需为首台 Client 配置 `accept_from`。节点间只允许[同版本缓存加速](lan-deployment.md)。
- 目标验证 SHA-256、节点和常用加载器；启用前暂停接单并等待旧任务结束。缺失节点时保留旧管线和校验过的文件，补好插件后重试。纯文件包完成不代表已验证推理能力。取消、手动回退与挂载限制见[部署和回退](lan-deployment.md#3-部署验证与回退)。
- `GET /api/v1/catalog` 返回 `offers`、`pending`、`signsCode` 和可选的 `pipelineDescriptions`。管线说明以就绪管线的 SHA-256 为键，省略工作流定义。
- `POST /api/v1/deployments` 接收 `{"target":"gpu-a","bundles":["<所选包的 id>"]}`。Server 默认和上次确认的 `assigned` 合并，再展开依赖。指定 `replace: true` 时仅保留本次选择及其依赖。只有显式传入 `{"target":"gpu-a","replace":true,"bundles":[]}` 才会清空。清空会等在途任务结束，保留文件和已运行的服务。
- `GET /api/v1/clients` 查看进度。激活前可用 `POST /api/v1/deployments/{id}/cancel` 取消。失败或取消不会成为新分配。丢失本地激活记录时，Server 尝试重新下发上次确认的版本，失败后等待管理员处理。
