# 在多台 Client 复用 ComfyUI 管线

按[中心部署说明](../../../../docs/server-catalog.md)运行 `mahoujin init-config --comfyui .`，自动生成 [runtime.toml](../../runtime.toml)、`assets/comfyui/pipelines/` 及独立的管理 `admin_token` 和节点 `client_token`。执行机只需在 [Client 接入配置](../../../../client/mahoujin-client.example.toml) 中填写 Server 地址和节点 token。链接固定到 GitHub Release / 提交、Hugging Face 提交和 PyPI wheel，未包含模型本体、凭据或任务素材。服务器是唯一配置来源；可选[局域网缓存加速](../../../../docs/lan-deployment.md)。`models.sha256` 仅供人工核对。

Server 在本目录按 `runtime.toml` 的 `path` 保存下载内容：`runtimes/` 放归档，`plugins/` 放插件与 wheel，`models/` 放权重。`mahoujin --check-config` 只读。Server 按需创建下载目录，也可自行建立相应目录并[手动导入已有文件](../../../../docs/server-catalog.md#手动导入与下载目录)。启动后校验通过即复用，不覆盖同名不同内容的文件。

`runtime.comfyui` 下按角色分三组：`pipelines` 6 条管线、`entries` 11 个安装入口、`assets` 9 个基础资源（运行时、插件、模型）。三组共用名称空间，`depends_on` 按 `name` 引用。

| 管线（`name`） | 显示别名（`alias`） | 权重 | 主要产物 |
|---|---|---|---|
| `comfyui-qwen-image-2-1-t2i-gguf-prompt` | Qwen 文生图 | Qwen Image 2.1 GGUF，3 个文件，约 10.42 GiB | PNG |
| `comfyui-trellis2-game-3d` | TRELLIS 游戏 3D | TRELLIS.2，5 个文件，约 8.34 GiB | GLB，目标 2 万面 |
| `comfyui-trellis2-image-to-3d` | TRELLIS 高精 3D | 与游戏版共用全部权重，不必重复复制 | GLB，目标 70 万面 |
| `comfyui-stable-audio-sfx` | Stable Audio 音效 | Stable Audio Open 1.0，2 个文件，约 5.35 GiB | MP3 音效 |
| `comfyui-qwen3-tts-design` | 千问音色设计 | Qwen3-TTS 12Hz 1.7B VoiceDesign，文字描述音色 | FLAC 配音 |
| `comfyui-qwen3-tts-clone` | 千问参考配音 | Qwen3-TTS 12Hz 1.7B Base，参考录音与逐字稿 | FLAC 配音 |

## 给在线 Client 部署

Server 清单不填写机器信息。等 Client 上线，在 Web「客户端」页打开目标机器的「部署管理」，按用途选**一个入口**。两列共用同一份正式管线 JSON 和模型包；不需要再手选依赖，也不必向 Client 复制 JSON。

| 用途 | 含运行时（Windows NVIDIA） | 使用已有环境 | 自动包含的模型包 |
|---|---|---|---|
| Qwen 文生图 | `qwen-image-2.1-nvidia` | `qwen-image-2.1` | `qwen-image-2.1-models` |
| TRELLIS 游戏版 | `trellis2-game-nvidia` | `trellis2-game` | `trellis2-models` |
| TRELLIS 高精版 | `trellis2-detail-nvidia` | `trellis2-detail` | `trellis2-models` |
| Stable Audio 音效 | `stable-audio-nvidia` | `stable-audio` | `stable-audio-models` |
| 千问音色设计 | `qwen3-tts-design-nvidia` | `qwen3-tts-design` | `qwen3-tts-design-models`、`qwen3-tts-tokenizer` |
| 千问参考配音 | `qwen3-tts-clone-nvidia` | `qwen3-tts-clone` | `qwen3-tts-base-models`、`qwen3-tts-tokenizer` |

- 先装游戏版，之后追加高精版，Client 会保留游戏版并复用已校验的 5 个模型。两条一起装选 `trellis2-nvidia` 或 `trellis2`；六条全装可选 `all-nvidia`。只预置权重则选 `*-models`，不会新增管线。
- 两条配音一起装选 `qwen3-tts-nvidia`，已有兼容插件时选 `qwen3-tts`。Server、Client 都要使用支持 `models/qwen-tts` 的版本（1.0.6 起）。插件和权重按摘要去重约 7.9 GiB。[配音部署及验收](../../../../docs/server-catalog.md#配音部署)。
- Server 从清单生成运行时、插件和 wheel 的文件摘要列表。首次装机选 Qwen 时，Client 在启动前安装 ComfyUI-GGUF 和两个离线 wheel。已有环境须提供 `UnetLoaderGGUF`，也可同批选 `comfyui-gguf` 并指定本机 `plugin_python`。见[插件与依赖安装](../../../../docs/server-catalog.md#3-自动安装自定义节点和-python-依赖)。

## 复用已有环境

1. 参考[组件部署](../../../../docs/deploy.md)准备环境。内置目录使用 ComfyUI 0.37.0，Qwen 还需要 ComfyUI-GGUF 的 `UnetLoaderGGUF`。在授权允许的前提下，从可信来源准备所选管线的权重。清单按管线分组，路径相对于 `ComfyUI/models/`。
2. 校验模型文件，确认 ComfyUI 的 `/object_info` 中有工作流所需的节点及模型选项。不要只凭同名文件判断版本，也不要直接覆盖已有的不同版本。
3. 在 `[client]` 指定 `comfyui_dir` 为 ComfyUI 数据根。确保端口与中心 `[runtime.comfyui]` 相同。`pipelines/` 只在 Server 上配置，Client 按中心分配领取。
4. 在 Web 分配所需管线。通过中心 `GET /api/v1/pipelines` 检查 `onlineResources`，需要参考图或参考音频时检查 `uploadResources`。同名管线应使用完全相同的定义和说明，见[多机共享规则](../../../../contracts/pipelines.md#多机共享)。正式使用前分别跑小任务验证产物；健康检查不执行推理。

## 校验完整模型集

Linux 或 Git Bash：在 `ComfyUI/models/` 目录执行 `sha256sum -c /path/to/models.sha256`。Windows PowerShell 在 `assets/comfyui/` 目录执行（按实际情况修改模型根目录）：

```powershell
$root = 'D:\Tools\ComfyUI\ComfyUI\models'
Get-Content .\models.sha256 | Where-Object { $_ -notmatch '^#' } | ForEach-Object {
    $expected, $file = $_ -split ' \*', 2
    $path = Join-Path $root $file
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { "缺失: $file" }
    elseif ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $expected) { "版本不同: $file" }
    else { "一致: $file" }
}
```

完整校验会读取约 33.2 GiB（含重复路径），不应在心跳中执行。哈希只用于与这份清单比对，不代表厂商签名或分发许可。
