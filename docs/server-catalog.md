# 从 GitHub、Hugging Face 和 PyPI 首次部署 ComfyUI

**目录只定义资源和依赖，不绑定机器。** Client 主动向 Server 发送心跳。管理员在 Web 的「客户端」页选择当前在线节点和一个或多个包，Server 展开依赖，Client 通过心跳领取计划并主动拉取文件。上线本身不会触发安装。其他 Client 只是可选的下载加速节点。 只有 Server 需要能访问上游。没有任何在线源 Client 时，也能给一台空机器部署运行时、插件及其 Python 依赖、权重、共享素材和正式管线。管线只有在目标 Client 验证并发布后才进入调度目录。

## 1. Server 配置

先升级 Server 和 Web，再升级参与部署的 Client。把 [comfyui 示例](../client/examples/comfyui/) 的 `server-catalog.toml` 和 `pipelines/` 一起放在 Server 的 `mahoujin.toml` 旁的 `comfyui/` 目录中。在 `mahoujin.toml` **顶层**增加：

```toml
catalog_file = 'comfyui/server-catalog.toml'
```

**启用前先删掉不需要的包**。Server 启动后即下载清单内全部文件，不是只下载分配给某一台机器的文件。完整样例共 16 个包：Windows NVIDIA 便携包、ComfyUI-GGUF 插件包、三个模型包、四个独立管线包，以及七个只引用依赖的组合包。仍只有 14 个上游文件和 4 份管线 JSON，Server 至少需要约 25.9 GiB，目标机器还需留出解压后的空间。先确认上游授权允许在你的机器间分发。

[完整清单](../client/examples/comfyui/server-catalog.toml)已列出 GitHub Release 及 10 个 Hugging Face 模型文件的版本化链接、安装路径与 SHA-256。下面是只安装一个模型的最小 `server-catalog.toml`，不需要 `pipelines/`：

```toml
key_env = 'MAHOUJIN_SYNC_KEY'

[[bundles]]
name = 'audio-encoder'
version = '1.0.0'
[[bundles.files]]
url = 'https://huggingface.co/ComfyUI-Wiki/t5-base/resolve/3b4fe6ab1442ee7c2325de799d52608b74d287cd/t5-base.safetensors'
path = 'models/text_encoders/t5-base.safetensors'
sha256 = 'a90903540cc02cbeb7ff9f823f1a80eb778c7e22426a0e620b01c77a5ec8f5b4'
# token_env = 'HF_TOKEN'
```

- `url` 是上游文件链接，不是仓库主页、本机路径或 Client 地址。接受 HTTPS GitHub Release 下载、归档、文件 `blob` / `raw`、`raw.githubusercontent.com` 和 Hugging Face 模型仓库的 `resolve` / `blob` 链接。页面链接会转换为文件链接。Python wheel 只接受 PyPI 的 `https://files.pythonhosted.org/packages/.../<原文件名>.whl` 直链，不接受 `token_env`、查询参数或重定向。优先固定到版本或提交，不使用会过期的 CDN 签名 URL。修改清单后重启 Server。
- `sha256` 必填，64 位小写十六进制。GitHub Release API 可查看 `assets[].digest`；HF LFS 文件可查 `https://huggingface.co/api/models/<组织>/<仓库>?blobs=true` 中的 `siblings[].lfs.sha256`。普通 Git `blobId` 不是文件 SHA-256。也可用 `Get-FileHash -Algorithm SHA256` 核对可信本地副本。
- `path` 使用 `/`，相对**目标 Client 的 `sync.root`**，不是 Server 路径。支持[允许的模型和输入目录](lan-deployment.md#2-源-client)及 `runtimes/<版本名>.7z`、`runtimes/<版本名>.zip` 和下文的 `plugins/`。文件按摘要在 Server 去重。Client 不覆盖同路径不同内容的文件。
- `pipeline_files` 可选，放在对应 `[[bundles]]` 下、首个 `[[bundles.files]]` 之前。明确列出相对于**资源目录 TOML** 的 ComfyUI 管线 JSON。Server 校验、规范化后分发，不扫描任意工作流目录。纯运行时或纯模型包不发布管线。
- 上游鉴权只在对应文件声明 `token_env`，值是 Server 上的环境变量名，不是 token 字符串。不要在 URL 中嵌入凭据。跨站跳转不携带上游 Authorization。下载链接、上游凭据和 Server 文件系统路径不会发给 Client。
- `depends_on` 在 `[[bundles]]` 内按名称引用同一目录的其他包。可以与文件和管线一起使用，也可以只声明依赖，组成一个整套安装包。旧版目录中的按机器自动分配段需要删除，否则未知字段校验会拒绝加载。

### 资源包依赖

**按管线选包**：在 Web「客户端 → 资源部署」中，Server 目录按实际依赖分为含运行时的单条管线、使用已有环境的单条管线、多管线组合、基础资源。展开对应分组即可查看用途和版本。勾选后会列出自动包含的依赖、去重后的文件合计和根据已安装清单估算的复用量，不含管线 JSON。实际复用以 Client 校验为准。参见[四条管线选包对照表](../client/examples/comfyui/README.md#给在线-client-部署)。

例如，目录中已有 `comfyui-nvidia`、`comfyui-gguf` 和 `qwen-image-2.1-models`。用 `pipeline_files` 单独声明工作流，`depends_on` 指向模型包；再加一个首次装机入口。已有环境和插件的 Client 选 `qwen-image-2.1`，空白 Windows NVIDIA 机器选 `qwen-image-2.1-nvidia`：

```toml
[[bundles]]
name = 'qwen-image-2.1'
version = '2.0.0'
depends_on = ['qwen-image-2.1-models']
pipeline_files = ['pipelines/image/qwen-image-2-1-t2i-gguf-prompt.pipeline.json']

[[bundles]]
name = 'qwen-image-2.1-nvidia'
version = '2.0.0'
depends_on = ['comfyui-nvidia', 'comfyui-gguf', 'qwen-image-2.1']
```

- 支持前向引用和多层依赖。未定义、重复或循环引用会在下载前报错。某项未缓存时，依赖它的包也不会开放部署。裁剪清单时请同步修改或移除引用这些包的组合包。
- Server 把依赖解析到具体的清单摘要，递归去重，统一检查本机授权、路径冲突、管线冲突和总量。Client 复核已安装的相同文件，不重新下载或覆盖。任一依赖未通过，整批不激活。
- 依赖版本变化会改变上层包的清单摘要，不会自动升级已经分配的计划。若更新共享依赖会破坏旧包的版本约束，请把受影响的上层包同时选上。旧版本停供导致计划等待时，取消后重新选择新版本。

**只装一条 3D 管线**：空白机器选 `trellis2-game-nvidia`，自动带入运行时、`trellis2-game` 和 `trellis2-models`，不发布高精版。以后在同一机器选择 `trellis2-detail` 即可追加高精版，5 个共享模型不变时只需传新的管线 JSON。若要裁剪 Server 目录只提供游戏版，保留 `trellis2-game-nvidia`、`comfyui-nvidia`、`trellis2-game`、`trellis2-models` 这四段及其文件声明即可。

### 从旧版混合包升级

1. 先完成或取消进行中的部署。替换 Server 上的目录和 `pipelines/`，重启 Server。旧清单 ID 不会自动指向新版本。原模型缓存可继续复核使用，不要删除 Client 的 `.mahoujin` 或已有文件。
2. 在目标 Client **重新选原来安装的最上层包**（例如 `trellis2`、`trellis2-nvidia`、`all-nvidia`），选择新版同名的 `2.0.0`。若有多个包锁定同一个旧依赖，请同批选上。新清单替换同名旧包，保留原管线，复用同内容文件。没有安装过旧包的机器可以直接选单条管线。
3. 旧 `trellis2` 已拥有两条管线，直接加装 `trellis2-game` 或 `trellis2-detail` 会因管线重名被拒绝。升级不是卸载，不会自动移除另一条。不要把本机 `pipeline_files` 或独立 Client 来源的同名管线与中心包重复部署。

## 2. Client 配置

Server 与参与的 Client 进程环境设置同一个 `MAHOUJIN_SYNC_KEY`，至少 32 字节，独立于管理 token 和 Client token。可在可信终端执行一次 `python -c "import secrets; print(secrets.token_hex(32))"`，通过安全渠道分发。所有持有者属于同一信任域；HTTP 本身不加密，跨不可信网络请使用 HTTPS 或加密组网。

**全新 Windows NVIDIA 机器**：将 [server-target.toml](../client/examples/comfyui/server-target.toml) 中的资源段加入本机 Client 配置，保留本机 `server_url`、`client_id`、`host_id` 和 `token`。压缩包路径和模型路径由 Server 目录决定，目标机器只配置本地数据根、启动方式与信任策略：

```text
comfy-data/                              # sync.root，不存在时创建
  runtimes/comfyui-0.37.0.7z             # 保留归档，用于校验及可选共享
  runtimes/comfyui-0.37.0/ComfyUI_windows_portable/
    python_embeded/python.exe
    ComfyUI/main.py
  models/                                # 模型跨运行时版本共用
  plugins/ComfyUI-GGUF/                   # 仅保留授权的 plugin.zip 和 wheel
  custom_nodes/ComfyUI-GGUF/             # 安装结果，依赖在其 .mahoujin-deps/ 下
  input/  output/  user/
  .mahoujin/                             # 本机状态、索引和分片
```

`runtime_sha256` 是本机对**可执行代码**的额外授权，需独立核对 GitHub 发布摘要。未设置时不能安装运行时。Client 在隔离目录解压，拒绝越界、链接、超过 30 万项或总展开大小超过 64 GiB 的包，再将目录放到去掉压缩后缀的位置。保留上游目录结构，不覆盖已有安装。解压后仅按本机 `start_dir` / `start_command` 启动，Server 不能指定命令。样例使用 `--base-directory` 将数据放回 `sync.root`。不同便携包的顶层目录、Python 和 GPU 要求可能不同，换包需核对启动路径。插件和 wheel 需要另一份独立的本地授权，不能通过授权运行时一并放行。

**已有 ComfyUI**：不选运行时包，在现有回环资源上关闭自动发现，在资源末尾加：

```toml
[resources.sync]
root = 'D:\Tools\ComfyUI\ComfyUI'
key_env = 'MAHOUJIN_SYNC_KEY'
accept_server = true
```

不要重复声明同名管线。目标可以使用 `pipeline_files = []` 和 `auto_pipelines = false`。每个 Client 只允许一个启用同步的回环 ComfyUI 资源，不能配置付费 API 密钥。服务可沿用本机启动设置。接收纯文件无需运行 ComfyUI；接收管线需要 `/object_info` 检查通过。

## 3. 自动安装自定义节点和 Python 依赖

**首次安装 Qwen**：使用样例中已配对的 `server-catalog.toml` 和 `server-target.toml`。等 Client 上线，在它的「资源部署」区域只勾选 `qwen-image-2.1-nvidia`。确认自动勾选的依赖和总大小后，点击部署。需要四条管线时选 `all-nvidia`，三套模型共用同一个运行时。

- `comfyui-gguf` 固定 `city96/ComfyUI-GGUF` 的提交 `373048b8`，补齐 `gguf==0.19.0`、`protobuf==6.33.5`。样例便携环境已提供 `sentencepiece`、NumPy、PyYAML、requests 和 tqdm。已有可用 `UnetLoaderGGUF` 时只选模型和管线，不重复装插件。TRELLIS.2 和 Stable Audio 样例不需要此插件。
- 在目标本机**独立核对** ZIP 和每个 wheel 的来源及 SHA-256，再保留示例中的 `plugin_python` 和 `[resources.sync.plugin_pins]`。前者是实际运行 ComfyUI 的 Python 解释器路径（相对 Client TOML，须有 pip），不是命令；后者是带引号的完整相对路径到摘要的映射。未授权、缺少或多出一个 wheel、文件改名或摘要不同，都会拒绝部署。只授权指定插件；无需插件时去掉整段。独立 Client 来源不能发布或安装插件。
- 首次部署先展开运行时，再离线安装插件，最后按 `start_command` 启动。已有解释器、尚未安装资源包且没有本地管线的机器配置插件授权后，也会等首次部署再启动。**把需要的插件和运行时放在同一批**。不会强杀已经运行的 ComfyUI；若它没加载新节点，请在空闲时重启 ComfyUI 并在 Web 重试，下载和安装结果可复用。没有配置自动启动时需自行启动服务。
- Client 从 `/object_info` 检查 `required_nodes` 和管线用到的节点及模型选项。检查失败不发布新管线。安装和激活是不同步骤：失败、取消或回退管线不会自动删除已落盘的插件。替换版本前先停服并备份，不要直接覆盖已有 `custom_nodes/<插件名>` 或 `plugins/<插件名>`。旧清单仍在使用时需保留对应授权。

### 添加其他插件

1. 参考示例的 `[[bundles]]`，声明 `name`、`version`、`required_nodes = ['节点的 class_type']`。同一包中用 `[[bundles.files]]` 列出 `plugins/<插件名>/plugin.zip` 和每个 `plugins/<插件名>/<原文件名>.whl`。每个文件均需 `url` 和 `sha256`。GitHub 源码 ZIP 允许一层仓库顶层目录，插件根必须有 `__init__.py`。不接受链接、越界路径、自带 `prestartup_script.py` 或 `.mahoujin-*` 安装保留项。插件 ZIP 最多展开 1 GiB，每个插件的 wheel 合计最多展开 4 GiB。
2. 以目标平台、Python 版本和运行时已有包为基准，在隔离环境确认缺少的直接及间接依赖。可从 `https://pypi.org/pypi/<包名>/<版本>/json` 的 `urls[]` 核对 `filename`、`url`、`digests.sha256`。**不会自动解析远端 requirements、运行 install.py、从源码构建或联网补依赖**。没有兼容 wheel、需要额外启动脚本或自定义安装器的插件，请先手工准备环境。
3. 在目标本机为该插件添加完整授权。Client 复核文件后用本机 Python 调用隔离模式的 pip，固定 `--no-index --no-deps --only-binary=:all: --require-hashes --target`，锁文件由 Client 生成。安装在暂存目录完成后再移入 `custom_nodes/`，不写入便携版 `site-packages`，不覆盖手工安装。固定的本地启动钩子将 `.mahoujin-deps` 追加到搜索路径，优先使用运行时已有包，不处理 `.pth`。**这是磁盘隔离，不是进程沙箱**：插件会在 ComfyUI 进程内运行，多插件的同名依赖可能冲突。只授权审查过的代码。

## 4. 操作与排查

- 资源部署使用心跳中的 `client_id` 和资源 ID，不按 IP 分配。每个 Client 应使用稳定且唯一的身份。离线节点不能新建部署，进行中的计划保留在 Server，同一 Client 重新上线后继续领取，不会转派给其他节点。失败或取消后需管理员明确重试。
- Web「客户端」显示中心缓存状态。选择目标卡片的「Server 目录」，勾选已就绪资源包部署。Server 在 `<data_dir>/catalog/sha256/` 下缓存并校验，支持上游 Range 续传和失败重试。已校验完成的包可独立部署。下载失败先看 Server 的上游 HTTP 状态、网络、磁盘和授权；校验失败不会发布。
- 可选加速：在已安装 Client 上设 `share_cache = true`，在目标的 `[resources.sync]` 加 `accept_from = ['gpu-a']`。Server 选择受信任且有同版本的在线副本，按部署授权；不可达或缺少分片时目标从 Server 补齐，混合下载校验失败则重新从 Server 下载。无需为首台 Client 配置 `accept_from`。直接选 Client 来源仍支持[旧直传方式](lan-deployment.md)，与 Server 目录分发不同。
- 目标验证 SHA-256、节点和常用加载器；启用前暂停接单并等待旧任务结束。缺失节点时保留旧管线和校验过的文件，补好插件后重试。纯文件包完成不代表已验证推理能力。取消、手动回退与挂载限制见[部署和回退](lan-deployment.md#4-部署验证与回退)。
- 管理 API：`GET /api/v1/catalog` 返回 `offers`、`pending` 和可选的 `pipelineDescriptions`（以就绪管线的 `sha256` 为键的用途说明，不含工作流定义）；`POST /api/v1/deployments` 发送 `{"source":"@server","target":"<在线客户端的 clientId>","bundles":["<所选包的 id>"]}`。这里只需传选中的包，返回的计划包含全部依赖。目标授权 Server 后省略 `source` 会优先匹配 Server。`GET /api/v1/clients` 查看部署进度；激活前可用 `POST /api/v1/deployments/{id}/cancel` 取消。
