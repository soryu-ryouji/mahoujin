# 生成组件下载与节点部署

> 首次部署请使用 [Server 资源目录](server-catalog.md)。本文供核对模型、制作工作流和验证已有环境使用。正式管线 JSON 只放在 Server。

本文介绍 ComfyUI 及其图像、3D、音效和配音模型、插件的安装与验收。Mahoujin 自身的构建、配置和调用见 [README](../README.md)、[Client 说明](../client/README.md) 和 [Skill](../skills/mahoujin/SKILL.md)。

## 1. 组件清单

| 机器 | 组件 | 版本 / 要求 | 体积 | 必需 |
|---|---|---|---|---|
| 生成机 | NVIDIA 驱动 | 与所选 ComfyUI / PyTorch 的 CUDA 版本兼容 | — | 是 |
| 生成机 | ComfyUI | 0.37 以上，建议最新稳定版 | 约 2 GB（portable 含 Python/PyTorch） | 是 |
| 生成机 | 生图模型 | 由 workflow 决定，见第 2.3 节 | 4～17 GB / 套 | 生图时必需 |
| 生成机 | ComfyUI 自定义节点 | ComfyUI-GGUF 等，由 workflow 决定 | 几 MB | 按 workflow |
| 生成机 | 音效模型 | Stable Audio Open 1.0 + T5 Base，见第 3 节 | 约 5.4 GB | 音效示例需要 |
| 生成机 | 配音模型及插件 | Qwen3-TTS Base + VoiceDesign 1.7B，见[配音部署](server-catalog.md#配音部署) | 去重约 7.9 GiB | 音色设计、参考配音 |
| 生成机 | `mahoujin-client` | 与本仓库同版本 | 约 15 MB | 是 |
| 调度机 | `mahoujin` Server + `web/` | 与本仓库同版本 | 约 20 MB | 是 |

每个 Client 管理一个 ComfyUI 实例。同一台机器的 `host_id` 应始终一致，Mahoujin 按 `host_id` 串行调度。

## 2. ComfyUI 全套组件

### 2.1 安装 ComfyUI

Windows + NVIDIA 用官方 portable 包，自带 Python 和 CUDA 版 PyTorch，不需要另装 Python 或 CUDA Toolkit：

<https://github.com/Comfy-Org/ComfyUI/releases/latest>

下载 `ComfyUI_windows_portable_nvidia.7z`，解压到短路径，例如 `D:\Tools\ComfyUI`，启动：

```powershell
D:\Tools\ComfyUI\run_nvidia_gpu.bat
```

浏览器打开 `http://127.0.0.1:8188`。命令行验证：

```powershell
Invoke-RestMethod 'http://127.0.0.1:8188/system_stats'
```

返回 JSON 里的 `comfyui_version` 即实际版本。`run_nvidia_gpu.bat` 默认只监听本机；Mahoujin 的 client 也通过本机地址转发，不需要把 8188 暴露到局域网。

要让 Client 自动启动 ComfyUI，请在 [Server 目录](server-catalog.md)分配含运行时的包。已有 ComfyUI 进程可直接使用该端口，启动器会先探测服务是否就绪。

从源码安装时用 `git clone https://github.com/Comfy-Org/ComfyUI`，再按官方 README 建虚拟环境装依赖。只有便携包无法满足的特殊环境才走这条路。

网络受限时 GitHub 直连可能被重置；下载 ComfyUI 和插件可以给 curl 加本机代理，例如：

```powershell
$env:HTTPS_PROXY = 'http://127.0.0.1:7890'
curl.exe -L --fail -C - -o ComfyUI_windows_portable_nvidia.7z `
  'https://github.com/Comfy-Org/ComfyUI/releases/latest/download/ComfyUI_windows_portable_nvidia.7z'
```

### 2.2 自定义节点

使用[中心资源目录自动安装](server-catalog.md#3-自动安装自定义节点和-python-依赖)时，Qwen 可随 `comfyui-gguf` 包安装插件和离线 wheel，不需要手工执行下面的命令。正式样例不依赖 Manager 或 Inspyrenet-Rembg。手工安装时只装 workflow 实际用到的节点：

| 节点 | 用途 | 仓库 | 目标目录 |
|---|---|---|---|
| ComfyUI-Manager | 在页面里安装/更新节点和模型 | <https://github.com/Comfy-Org/ComfyUI-Manager> | `custom_nodes\ComfyUI-Manager` |
| ComfyUI-GGUF | 加载 `.gguf` 扩散模型（Qwen-Image 2.1 量化版必需） | <https://github.com/city96/ComfyUI-GGUF> | `custom_nodes\ComfyUI-GGUF` |
| ComfyUI-Inspyrenet-Rembg | 抠图 / 透明底兜底 | <https://github.com/john-mnz/ComfyUI-Inspyrenet-Rembg> | `custom_nodes\comfyui-inspyrenet-rembg` |

安装示例（以 portable 的 `D:\Tools\ComfyUI` 为例）：

```powershell
$comfy = 'D:\Tools\ComfyUI\ComfyUI'
Set-Location "$comfy\custom_nodes"
git clone https://github.com/Comfy-Org/ComfyUI-Manager.git
git clone https://github.com/city96/ComfyUI-GGUF.git
git clone https://github.com/john-mnz/ComfyUI-Inspyrenet-Rembg.git comfyui-inspyrenet-rembg

& 'D:\Tools\ComfyUI\python_embeded\python.exe' -m pip install gguf `
  -i https://pypi.tuna.tsinghua.edu.cn/simple
& 'D:\Tools\ComfyUI\python_embeded\python.exe' -m pip install -r `
  "$comfy\custom_nodes\comfyui-inspyrenet-rembg\requirements.txt" `
  -i https://pypi.tuna.tsinghua.edu.cn/simple
```

装完重启 ComfyUI。页面里能看到 `Unet Loader (GGUF)` 节点，或接口返回 `UnetLoaderGGUF`，才算生效：

```powershell
(Invoke-RestMethod 'http://127.0.0.1:8188/object_info').UnetLoaderGGUF
```

### 2.3 模型

模型不是固定一套，由 workflow 里的加载节点决定。先看 workflow，再决定下载什么，不要先下 20 GB 再对不上。

查看方法：把 API Format workflow 里所有 `class_type` 和加载节点的文件名列出来。例如 `UnetLoaderGGUF` 的 `unet_name`、`CLIPLoader` 的 `clip_name`、`VAELoader` 的 `vae_name`、`CheckpointLoaderSimple` 的 `ckpt_name`，就是必须存在的文件。请求 `/object_info` 能看到当前实例实际可选的清单。

#### 方案 A：Qwen-Image 2.1（GGUF，8 GB 显存可用）

| 文件 | 作用 | 大小 | 目标目录 | 来源 |
|---|---|---|---|---|
| `qwen_image_2.1-Q4_K.gguf` | 扩散主干，Q4 量化 | 约 4.0 GB | `models\diffusion_models\` | <https://huggingface.co/leejet/Qwen-Image-2.1-GGUF> |
| `qwen3vl_8b_w4a8.safetensors` | 文本编码器，没有它提示词无法被理解 | 约 6.0 GB | `models\text_encoders\` | <https://huggingface.co/Comfy-Org/Qwen-Image-2.1> |
| `qwen_image_2.1_vae_bf16.safetensors` | VAE，潜空间解码成图片 | 约 0.64 GB | `models\vae\` | <https://huggingface.co/Comfy-Org/Qwen-Image-2.1> |

显存更宽裕时可以把主干换成同仓库的 `qwen_image_2.1-Q6_K.gguf`（约 5.6 GB）；12 GB 以下先用 Q4_K。

对应工作流里的加载节点：

- 主干 → `Unet Loader (GGUF)`，选 `qwen_image_2.1-Q4_K.gguf`
- 文本编码器 → `CLIPLoader`，类型选 `qwen_image`，选 `qwen3vl_8b_w4a8.safetensors`
- VAE → `VAELoader`，选 `qwen_image_2.1_vae_bf16.safetensors`

#### 方案 B：FLUX.1-dev（单文件 checkpoint）

| 文件 | 作用 | 大小 | 目标目录 | 来源 |
|---|---|---|---|---|
| `flux1-dev-fp8.safetensors` | 一体化 checkpoint（UNet + CLIP + VAE） | 约 16.4 GB | `models\checkpoints\` | <https://huggingface.co/Comfy-Org/flux1-dev> |

用 `CheckpointLoaderSimple` 加载。FP8 版本在 8 GB 显卡上可跑，但比 Qwen Q4 慢、占内存更多。

#### 下载命令

优先用代理直连 Hugging Face（有代理时速度最好）：

```powershell
$env:HTTPS_PROXY = 'http://127.0.0.1:7890'
$models = 'D:\Tools\ComfyUI\ComfyUI\models'
curl.exe -L --fail -C - -o "$models\diffusion_models\qwen_image_2.1-Q4_K.gguf" `
  'https://huggingface.co/leejet/Qwen-Image-2.1-GGUF/resolve/main/qwen_image_2.1-Q4_K.gguf'
curl.exe -L --fail -C - -o "$models\text_encoders\qwen3vl_8b_w4a8.safetensors" `
  'https://huggingface.co/Comfy-Org/Qwen-Image-2.1/resolve/main/text_encoders/qwen3vl_8b_w4a8.safetensors'
curl.exe -L --fail -C - -o "$models\vae\qwen_image_2.1_vae_bf16.safetensors" `
  'https://huggingface.co/Comfy-Org/Qwen-Image-2.1/resolve/main/vae/qwen_image_2.1_vae_bf16.safetensors'
```

没有代理时改用镜像。`hf` CLI 会自己处理重定向和断点：

```powershell
$env:HF_ENDPOINT = 'https://hf-mirror.com'
$env:HF_HUB_DISABLE_XET = '1'
hf download leejet/Qwen-Image-2.1-GGUF qwen_image_2.1-Q4_K.gguf `
  --local-dir 'D:\Tools\ComfyUI\ComfyUI\models\diffusion_models'
hf download Comfy-Org/Qwen-Image-2.1 `
  text_encoders/qwen3vl_8b_w4a8.safetensors vae/qwen_image_2.1_vae_bf16.safetensors `
  --local-dir 'D:\Tools\ComfyUI\ComfyUI\models'
```

下载后确认文件大小不为 0，再重启 ComfyUI，用 `/object_info` 确认文件名出现在对应加载节点的选项里。不要改文件名大小写和目录，ComfyUI 按目录分类。

### 2.4 保存 API Format workflow

中心管线 JSON 的 `config.workflow` 使用 **API Format**。

1. 在 ComfyUI 里搭好并跑通工作流。
2. 打开设置，启用 Dev Mode（不同前端版本菜单名略有差异）。
3. 在 `Workflow` 菜单选择 `Export (API)`，保存为临时文件。
4. 用文本编辑器确认 JSON 是节点 ID 到 `class_type` 的映射；UI Format 会是 `nodes`、`links` 数组。
5. 参考[正式管线](../server/deploy/assets/comfyui/pipelines/)，填写名称、可选的显示别名 `alias`、必填的说明 `description`、产物类型、输入契约和 `config.workflow`。将管线 JSON 放到 Server，在 `runtime.toml` 的 `[[runtime.comfyui.pipelines]]` 块用 `file` 引用它，在 Web 给在线 Client 分配对应的 Bundle。

### 2.5 验收

```powershell
# 服务在线
Invoke-RestMethod 'http://127.0.0.1:8188/system_stats'
# 模型和节点已加载
(Invoke-RestMethod 'http://127.0.0.1:8188/object_info').CheckpointLoaderSimple
```

再用一个最小 workflow 跑一张 512×512 图，确认能出图、能在 ComfyUI 的 `output` 目录看到文件。只看到模型名称、没跑出图，不算完成。

### 2.6 3D 生成模型（可选）

ComfyUI 0.34 起内核自带 3D 节点（`Save3DAdvanced`、`Trellis2ShapeStage`、`TripoSplatConditioning` 等），不需要装自定义节点，也不需要降级 PyTorch。0.37 实测可用。

两条开源路线：

| 路线 | 显存 | 产物 | 适用 |
|---|---|---|---|
| TRELLIS.2（微软，4B，MIT） | 官方参考 24 GB；INT8 权重 4.89 GiB 也不等于 8 GB 能跑 | 带 PBR 贴图的 GLB，最高 1536³ | 有 16 GB 以上显卡时质量最好 |
| TripoSplat（VAST） | 模型合计约 3.1 GiB，轻量 | 高斯泼溅 SPZ，可 `SplatToMesh` 转 GLB | 8 GB 显卡 |

模型文件（1 GiB = 1,073,741,824 字节）：

| 文件 | 目标目录 | 大小 | 作用 |
|---|---|---|---|
| `trellis_2_int8_convrot.safetensors` | `models\diffusion_models\` | 4.89 GiB | TRELLIS.2 主干，INT8 |
| `trellis_2_shape_vae_bf16.safetensors` | `models\vae\` | 1.02 GiB | 结构与形状解码 |
| `trellis_2_texture_vae_bf16.safetensors` | `models\vae\` | 0.88 GiB | 贴图解码 |
| `dino_v3_vit_l.safetensors` | `models\clip_vision\` | 1.13 GiB | 图像条件编码 |
| `birefnet.safetensors` | `models\background_removal\` | 0.41 GiB | 去背景，两条路线共用 |
| `triposplat_fp16.safetensors` | `models\diffusion_models\` | 0.69 GiB | TripoSplat 主干 |
| `triposplat_vae_decoder_fp16.safetensors` | `models\vae\` | 0.54 GiB | 泼溅解码 |
| `flux2-vae.safetensors` | `models\vae\` | 0.31 GiB | 潜空间编码 |
| `dino_v3_vit_h.safetensors` | `models\clip_vision\` | 1.57 GiB | TripoSplat 图像条件 |

Hugging Face 直连在大陆经常超时，单连接走镜像也只有 1 MB/s 左右。`tools/hf-download.ps1` 把文件切块后用多个连接并发拉取，默认走 `hf-mirror.com`，中断重跑只补缺失的分块：

```powershell
$root = 'D:\Tools\ComfyUI\ComfyUI\models'
.\tools\hf-download.ps1 -Repo Comfy-Org/TRELLIS.2 -Root $root -Files @(
  'diffusion_models/trellis_2_int8_convrot.safetensors',
  'vae/trellis_2_shape_vae_bf16.safetensors',
  'vae/trellis_2_texture_vae_bf16.safetensors',
  'clip_vision/dino_v3_vit_l.safetensors'
)
.\tools\hf-download.ps1 -Repo VAST-AI/TripoSplat -Root $root -Files @(
  'diffusion_models/triposplat_fp16.safetensors',
  'vae/triposplat_vae_decoder_fp16.safetensors',
  'vae/flux2-vae.safetensors',
  'clip_vision/dino_v3_vit_h.safetensors'
)
.\tools\hf-download.ps1 -Repo Comfy-Org/BiRefNet -Root $root -Files @(
  'background_removal/birefnet.safetensors'
)
```

有稳定代理时把 `-Endpoint` 换成 `https://huggingface.co`，或者连同 `HTTPS_PROXY` 一起用。

跑通一次：ComfyUI 模板库 → 3D → “Pixal3D & TRELLIS.2: Image to Model” 或 “TripoSplat: Image to Gaussian Splat”，丢一张图执行。产物在 `ComfyUI\output\3d\ComfyUI\`，TRELLIS.2/Pixal3D 出 `.glb`，TripoSplat 出 `.spz`。8 GB 显卡跑 TRELLIS.2 需要先试；OOM 就退回 TripoSplat 或 Hunyuan3D-2（内置，几何 5–6 GB，不带贴图）。

实测：RTX 4060 Laptop 8 GB，TRELLIS.2 INT8、`target_resolution=1024`，首次约 2 分 30 秒，峰值显存约 7.2 GB，产出 66 MB 的 GLB。TRELLIS.2 升采样目标分辨率最低 1024（节点 `min=1024`），想再省显存只能换模型，不能往下调。

模板是按较新 ComfyUI 写的，装的是旧版本时要先对齐节点签名。0.37 的 `RemeshMesh` 用 `sign_mode` 动态下拉（`udf` / `sdf`），官方模板里的 `sign_mode: "solid"` 会被校验拒绝，且 `sign_mode.fill`、`sign_mode.qef` 不是有效字段。用 `server/cmd/workflow-convert` 转换后要改成：

```json
"sign_mode": "udf",
"sign_mode.qef": true,
"sign_mode.drop_inverted_components": true,
"sign_mode.drop_enclosed_components": false
```

另外，官方模板把 Pixal3D 和 TRELLIS.2 画在同一张图里，靠 `ComfySwitchNode` 切换。ComfyUI 会执行图里所有节点，所以合并模板要求两套 UNet（约 11 GB）同时装；8 GB 机器必须裁掉一条分支，只保留 TRELLIS.2 那条（删掉 Pixal3D 条件、Pixal3D UNETLoader、MoGe 节点和对应的 switch）。

按 2.4 导出工作流，在中心管线 JSON 中填写 `"kind": "3d"`。参见 [TRELLIS 游戏版](../server/deploy/assets/comfyui/pipelines/3d/trellis2-game-3d.pipeline.json)。

3D 任务在 Mahoujin 里的行为：

- 产物来自 ComfyUI history 的 `3d` 字段，和图片一样集中下载；`.glb` 的媒体类型是 `model/gltf-binary`。
- 控制台只预览图片/音频/视频，3D 文件显示为普通文件，只能下载。
- 参考图可以直接放进任务 input：`"image": "data:image/png;base64,..."` 会在创建任务时落成文件，等调度到节点后再上传进 ComfyUI 的 `input\`，替换 `{{image}}`。也支持先 `POST /api/v1/files` 拿 `file:<id>` 引用。不需要预先往 ComfyUI 的 `input\` 放图。

#### 包体优化（小游戏）

同一张参考图、同一套 TRELLIS.2，不同档位的实测体积：

| 档位 | 纹理 | 面数 | GLB |
|---|---|---|---|
| 默认（模板原值） | 基础色 4096、法线 2048、AO 1024 | 694k | 66.1 MB |
| 游戏档（`trellis2-game-3d`） | 1024 / 1024 / 512 | 19.8k | 4.98 MB |
| 游戏档 + meshopt + WebP 1024 | WebP 1024 | 19.8k | 0.78 MB |
| 游戏档 + Draco + WebP 512 | WebP 512 | 19.8k | 0.37 MB |

[游戏档工作流](../server/deploy/assets/comfyui/pipelines/3d/trellis2-game-3d.pipeline.json) 相对默认档调整了以下四个参数。

| 参数 | 默认 | 游戏档 | 说明 |
|---|---|---|---|
| `DecimateMesh.target_face_count` | 700000 | 20000 | 面数是体积和性能的第一来源 |
| `PrimitiveInt`（接 `UnwrapMesh.resolution` 和 `BakeTextureFromVoxel.texture_size`） | 4096 | 1024 | 基础色贴图边长 |
| `BakeNormalMapFromMesh.resolution` | 2048 | 1024 | 法线贴图 |
| `BakeAmbientOcclusion.resolution` | 1024 | 512 | AO 贴图 |
| `RemeshMesh.resolution` | 768 | 512 | 重建密度，配合降面更快 |

拿到 GLB 之后还能再压一层，用 [tools/optimize-glb.ps1](../tools/optimize-glb.ps1)（封装 `@gltf-transform/cli`）：

```powershell
# 1024 纹理 + meshopt，约 0.8 MB，适合主角和主要道具
.\tools\optimize-glb.ps1 -Path .\mahoujin-output\game-axe.glb -Preset balanced

# 512 纹理 + meshopt，约 0.4 MB，适合场景小物件
.\tools\optimize-glb.ps1 -Path .\mahoujin-output\game-axe.glb -Preset small

# 512 纹理 + Draco，约 0.35 MB，运行时需要 Draco 解码器
.\tools\optimize-glb.ps1 -Path .\mahoujin-output\game-axe.glb -Preset tiny
```

引擎侧注意：

- meshopt 和 Draco 是 glTF 扩展，不是所有运行时都默认支持。three.js 要挂 `MeshoptDecoder` 或 `DRACOLoader`，Godot 4 支持 meshopt 不支持 Draco，Unity 用 glTFast 两者都行，微信/抖音小游戏需要把解码器打进包，体积会反过来吃掉一点收益。
- 不确定引擎支持情况时用 `-Preset texture-only`：只转 WebP 贴图，不碰几何，任何 glTF 2.0 运行时都能读。
- WebP 贴图在 iOS 14+ / Android 4.0+ 的 WebGL 里都可用；要兼容极老机型可以改回 PNG，但体积会翻几倍。
- 小游戏单模型预算参考：主角 1–2 MB、道具 0.3–0.8 MB、场景小物件 0.2 MB 以内。生成完先用 `-Preset small` 压，再按引擎支持情况决定是否启用几何压缩。

## 3. Stable Audio 音效（可选）

1. 在中心目录保留 `stable-audio-models`、`stable-audio` 和所需运行时。见[音效说明](../tools/sfx/README.md)。
2. 在 Web 分配 `stable-audio-nvidia`，已有运行环境可选 `stable-audio`。Client 会验证模型和节点。
3. 按 [HTTP 接口说明](../skills/mahoujin/references/api.md) 查询 `GET /api/v1/pipelines`，确认音效管线在线。用任意 HTTP 工具将[音效示例](../skills/mahoujin/references/comfyui.md#stable-audio-音效--mp3)提交到 `POST /api/v1/jobs`，带上新的 `Idempotency-Key`。若使用 [test.input.json](../tools/sfx/test.input.json)，只将其内容放在请求的 `input` 字段中。
4. 使用返回的任务 ID 查询 `GET /api/v1/jobs/{id}?wait=30`，成功后下载 `artifacts` 中的 MP3。

若控制台没有节点，请检查 Server 地址、client token、`advertise_url` 及防火墙的 TCP 9100 端口。

## 4. 验收清单

- [ ] ComfyUI `/system_stats` 返回版本号。
- [ ] workflow 需要的 `class_type` 在 `/object_info` 中存在。
- [ ] workflow 需要的模型文件出现在对应加载节点的选项里。
- [ ] Server 目录引用正式管线 JSON，Client 已按分配完成校验，管线有在线资源。
- [ ] 如部署了音效模型，测试任务返回 `succeeded`，中心可下载并播放 `sfx-test.mp3`。
- [ ] 如部署了配音模型，按[配音示例](../skills/mahoujin/references/comfyui.md#千问音色设计--flac)生成原创录音，再上传为参考录音合成新台词，确认两份 FLAC 均可播放。
- [ ] `mahoujin-client` 心跳正常，控制台能看到节点和管线。

## 5. 版本维护

更新 ComfyUI 或模型后，在中心同步修改资源清单与管线模板，重新分配受影响的包。

模型和运行库的授权以各自来源仓库为准，对外分发前单独确认。
