# 生成组件下载与节点部署

本文补全 Mahoujin 依赖的外部组件获取方式：ComfyUI 及其模型、插件，YuE2 运行库与模型，以及把 YuE2 做成可一键部署节点包的流程。

README、`client/README.md`、`skills/mahoujin/` 讲的是 Mahoujin 自身的构建、配置和调用，不包含这些组件的安装步骤。`tools/yue2-node/README.md` 只讲从已安装的 Studio 打包，也不包含 Studio、运行库和模型的首次获取。

## 1. 组件清单

| 机器 | 组件 | 版本 / 要求 | 体积 | 必需 |
|---|---|---|---|---|
| 生成机 | NVIDIA 驱动 | 580 或更新（YuE2 CUDA 13 与 ComfyUI 都依赖） | — | 是 |
| 生成机 | ComfyUI | 0.37 以上，建议最新稳定版 | 约 2 GB（portable 含 Python/PyTorch） | 生图时必需 |
| 生成机 | 生图模型 | 由 workflow 决定，见第 2.3 节 | 4～17 GB / 套 | 生图时必需 |
| 生成机 | ComfyUI 自定义节点 | ComfyUI-GGUF 等，由 workflow 决定 | 几 MB | 按 workflow |
| 生成机 | YuE2 运行库 | `yue2.cpp` 892b9b0，CUDA 13，Windows x64 | 约 200 MB（含 cuBLAS） | 音频时必需 |
| 生成机 | YuE2 模型 | Q6_K 主模型 + VAE + companion + 转谱 | 约 4.3 GiB | 音频时必需 |
| 生成机 | `mahoujin-client` | 与本仓库同版本 | 约 15 MB | 是 |
| 调度机 | `mahoujin` Server + `web/` | 与本仓库同版本 | 约 20 MB | 是 |

同一台机器可以同时声明 ComfyUI 和 YuE2，但两者不能同时执行生成任务；Mahoujin 按 `host_id` 串行调度。装组件、下载模型不占显存，可以并行；开始生成前先看显存。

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

从源码安装时用 `git clone https://github.com/Comfy-Org/ComfyUI`，再按官方 README 建虚拟环境装依赖。只有便携包无法满足的特殊环境才走这条路。

网络受限时 GitHub 直连可能被重置；下载 ComfyUI 和插件可以给 curl 加本机代理，例如：

```powershell
$env:HTTPS_PROXY = 'http://127.0.0.1:7890'
curl.exe -L --fail -C - -o ComfyUI_windows_portable_nvidia.7z `
  'https://github.com/Comfy-Org/ComfyUI/releases/latest/download/ComfyUI_windows_portable_nvidia.7z'
```

### 2.2 自定义节点

只装 workflow 实际用到的节点。下面三个是当前美术管线用到的：

| 节点 | 用途 | 仓库 | 目标目录 |
|---|---|---|---|
| ComfyUI-Manager | 在页面里安装/更新节点和模型 | <https://github.com/Comfy-Org/ComfyUI-Manager> | `custom_nodes\ComfyUI-Manager` |
| ComfyUI-GGUF | 加载 `.gguf` 扩散模型（Qwen-Image 2.1 量化版必需） | <https://github.com/leejet/ComfyUI-GGUF> | `custom_nodes\ComfyUI-GGUF` |
| ComfyUI-Inspyrenet-Rembg | 抠图 / 透明底兜底 | <https://github.com/john-mnz/ComfyUI-Inspyrenet-Rembg> | `custom_nodes\comfyui-inspyrenet-rembg` |

安装示例（以 portable 的 `D:\Tools\ComfyUI` 为例）：

```powershell
$comfy = 'D:\Tools\ComfyUI\ComfyUI'
Set-Location "$comfy\custom_nodes"
git clone https://github.com/Comfy-Org/ComfyUI-Manager.git
git clone https://github.com/leejet/ComfyUI-GGUF.git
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

Mahoujin 自动发现只接受 **API Format**，普通页面导出的 UI Format 不会被执行。

1. 在 ComfyUI 里搭好并跑通工作流。
2. 打开设置，启用 Dev Mode（不同前端版本菜单名略有差异）。
3. 菜单 `Workflow` → `Export (API)`，保存到 ComfyUI 的 workflow 目录。
4. 用文本编辑器确认 JSON 是节点 ID 到 `class_type` 的映射；UI Format 会是 `nodes`、`links` 数组。

client 上线后，Server 首次心跳会读取已保存的 workflow，每 5 分钟同步一次。也可以手动触发：

```powershell
curl.exe -X POST 'http://127.0.0.1:8080/api/v1/nodes/{节点ID}/discover' `
  -H 'Authorization: Bearer 管理token'
```

### 2.5 验收

```powershell
# 服务在线
Invoke-RestMethod 'http://127.0.0.1:8188/system_stats'
# 模型和节点已加载
(Invoke-RestMethod 'http://127.0.0.1:8188/object_info').CheckpointLoaderSimple
```

再用一个最小 workflow 跑一张 512×512 图，确认能出图、能在 ComfyUI 的 `output` 目录看到文件。只看到模型名称、没跑出图，不算完成。

## 3. YuE2 全套组件

### 3.1 两种部署形态

| 形态 | 用途 | 是否带界面 | 是否适合目标节点 |
|---|---|---|---|
| YuE2 Studio | 写歌、试听、调参数，官方桌面程序 | 有 | 不建议，依赖桌面环境 |
| 独立节点包 | 只跑 `yue-server` + `mahoujin-client` | 无 | 建议，一键部署 |

节点包不依赖 Studio、Python、CUDA Toolkit 或 Go。制作机需要 Studio（或它的安装包）提供 `yue-server` 和 CUDA 13 运行库。

### 3.2 固定版本

- 引擎：`yue2.cpp` commit `892b9b0311512a1c45e42d6403881d17a991b87c`（2026-11-20）。
- 后端：CUDA 13，Windows x64。
- 驱动：NVIDIA 580 或更新；旧驱动不能靠删参数绕过。
- 主模型：YuE2-3B-Q6_K；同包附带 VAE、decoder companion、SheetSage2、MERT。
- 参考显卡：RTX 4060 8 GB。

版本和哈希都固定在 [tools/yue2-node/models.json](../tools/yue2-node/models.json)，不要手工替换包内文件。

### 3.3 获取运行库

官方安装包：<https://github.com/timoncool/YuE2-Studio/releases>，下载 `YuE2.Studio_5.0.0_x64-setup.exe` 或 `YuE2-Studio-5.0.0-portable-windows-x64.zip`。安装包里的 `resources\yue2-cpp` 就是固定版本的运行库。

不安装 Studio，直接用 7z 从安装包提取（制作机需要 7-Zip）：

```powershell
7z x 'C:\Users\ryouji\Downloads\YuE2.Studio_5.0.0_x64-setup.exe' `
  '-oD:\Tools\YuE2 Studio' 'resources\yue2-cpp\*' -y
Get-Content 'D:\Tools\YuE2 Studio\resources\yue2-cpp\runtime.json'
```

`runtime.json` 的 `commit` 必须等于上面固定的 commit，否则先更新 `models.json` 再重新验证，不要混用版本。

**cuBLAS 不在 Studio 包里。** Studio 运行时依赖系统 CUDA 或它自己的更新机制；独立节点包必须自带。`package.ps1` 会按以下顺序找 `cublas64_13.dll`、`cublasLt64_13.dll`、`cudart64_13.dll`：

1. `-CudaRuntimeDirectory` 指定的目录；
2. `CUDA_PATH\bin`；
3. `C:\Program Files\NVIDIA GPU Computing Toolkit\CUDA\v13*\bin`。

都没有时装 CUDA 13 Toolkit，或直接指向 ComfyUI 便携包自带的 PyTorch CUDA 库：

```powershell
'D:\Tools\ComfyUI\python_embeded\Lib\site-packages\torch\lib'
```

### 3.4 模型

| 文件 | 作用 | 字节数 | 来源 |
|---|---|---|---|
| `YuE2-3B-Q6_K.gguf` | 歌曲生成主模型 | 2,943,331,072 | `Serveurperso/YuE2-GGUF` |
| `YuE2-Vae-F32.gguf` | 音频 VAE | 530,497,344 | `Serveurperso/YuE2-GGUF` |
| `nar_lora_joint_v9.safetensors` | decoder companion | 140,560,592 | `Mothersuperior/yue2-mothersuperior-realaudio-tokenizer-v4` |
| `SheetSage2-Q8_0.gguf` | 录音转谱 | 105,629,856 | `Serveurperso/YuE2-GGUF` |
| `MERT-v2-FullSong-Q8_0.gguf` | SheetSage2 的编码器 | 902,283,712 | `Serveurperso/YuE2-GGUF` |

完整 URL、SHA-256 见 `tools/yue2-node/models.json`。五个文件合计约 4.3 GiB。

下载到缓存目录，`package.ps1` 会复用并校验：

```powershell
$env:HTTPS_PROXY = 'http://127.0.0.1:7890'
$cache = 'D:\Tools\yue2-models'
New-Item -ItemType Directory -Path $cache -Force | Out-Null
$assets = Get-Content .\tools\yue2-node\models.json -Raw | ConvertFrom-Json
foreach ($m in $assets.models) {
  curl.exe -L --fail --retry 10 --retry-all-errors -C - `
    --output (Join-Path $cache ($m.name + '.part')) $m.url
  if ((Get-Item (Join-Path $cache ($m.name + '.part'))).Length -ne [long]$m.bytes) {
    throw "大小不符：$($m.name)"
  }
  Move-Item (Join-Path $cache ($m.name + '.part')) (Join-Path $cache $m.name) -Force
}
```

没有代理时把 `$m.url` 里的 `https://huggingface.co/` 换成 `https://hf-mirror.com/`，或给 `package.ps1` 传 `-HuggingFaceMirror 'https://hf-mirror.com'` 让它直接下载。

### 3.5 一键构建节点包

在仓库根目录执行：

```powershell
.\tools\yue2-node\package.ps1 `
  -StudioRoot 'D:\Tools\YuE2 Studio' `
  -ModelDirectory 'D:\Tools\yue2-models' `
  -CudaRuntimeDirectory 'D:\Tools\ComfyUI\python_embeded\Lib\site-packages\torch\lib'
```

脚本会：

1. 复制 `node/` 下的 `configure.ps1`、`start.ps1`、`stop.ps1`、`verify.ps1` 和目标机 README；
2. 复制 CUDA 13 运行库，补齐 cuBLAS/cudart；
3. 复制五个模型，逐个校验字节数和 SHA-256；
4. 构建 `mahoujin-client.exe`；
5. 生成 `manifest.json`、完整目录和 ZIP。

输出：

```text
release\yue2-node-windows-x64-cuda13-full\
release\yue2-node-windows-x64-cuda13-full.zip
release\yue2-node-windows-x64-cuda13-full.zip.sha256
```

首次构建至少留 16 GiB 磁盘空间（模型缓存、目录和 ZIP）。输出目录或 ZIP 已存在时脚本会停止；更新时先删除旧输出，确认无误后再重建。

### 3.6 目标机一键部署

把 ZIP 复制到目标机，解压到例如 `D:\AI\yue2-node`，打开 PowerShell：

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\verify.ps1                  # 完整校验；-Quick 只查缺失和大小
.\configure.ps1 -ServerUrl 'http://中心服务器IP:8080' -NodeId 'gpu-pc-01'
.\start.ps1
```

`configure.ps1` 会提示输入 client token，并写入 `mahoujin-client.toml`。YuE2 资源不写 `pipelines`，Server 首次心跳会自动创建 `yue2-song` 并关联。同一台机器如果还有 ComfyUI 的 client，两边必须使用相同的 `host_id`，否则 GPU 任务可能并行。

只验证 YuE2，不接 Mahoujin：

```powershell
.\start.ps1 -ServerOnly
Invoke-RestMethod 'http://127.0.0.1:18087/health'
Invoke-RestMethod 'http://127.0.0.1:18087/props'
.\stop.ps1
```

`/props` 返回模型路径、companion、上下文和默认参数。生成测试会真正占显存，先确认同机没有 ComfyUI 或其他 GPU 任务：

```powershell
$body = @{
  style = 'Mandarin, warm city pop, gentle female voice, electric piano, 92 BPM'
  lyrics = "[Verse 1]`n雨停在城市边缘`n灯光落在伞沿"
  duration = 15
  output_format = 'mp3'
} | ConvertTo-Json
$job = Invoke-RestMethod -Method Post -Uri 'http://127.0.0.1:18087/synth' `
  -ContentType 'application/json' -Body $body
Invoke-RestMethod "http://127.0.0.1:18087/job?id=$($job.id)"
```

状态变为 `done` 后，用 `GET /job?id=<id>&result=1` 取 multipart 结果。15 秒短测只验证链路，正式使用前再按真实时长跑一次。

### 3.7 常见问题

- **模型下载中断**：`.part` 保留，重新执行同一 curl 命令会续传。
- **`yue-server` 启动报缺少 DLL**：先跑 `verify.ps1`；多半是 cuBLAS/cudart 没进 `runtime\`，或用了旧驱动。
- **端口被占用**：`start.ps1 -Port` 和 `configure.ps1 -YuePort` 要改成同一个值。
- **节点不在控制台**：检查 Server 地址、client token、`advertise_url`，以及目标机防火墙是否放行 TCP 9100。
- **生成很慢或卡住**：确认同机没有 ComfyUI 任务；8 GB 显卡不要同时驻留两个模型。

## 4. 验收清单

- [ ] ComfyUI `/system_stats` 返回版本号。
- [ ] workflow 需要的 `class_type` 在 `/object_info` 中存在。
- [ ] workflow 需要的模型文件出现在对应加载节点的选项里。
- [ ] workflow 以 API Format 保存，Server 能发现为管线。
- [ ] `verify.ps1` 通过，`manifest.json` 中模型哈希与 `models.json` 一致。
- [ ] YuE2 `/health`、`/props` 正常。
- [ ] 一次短音频生成返回 `done` 并能取回 MP3。
- [ ] `mahoujin-client` 心跳正常，控制台能看到节点和管线。

## 5. 版本维护

升级 YuE2 时不要直接替换包内文件。先确认新 Studio 的 `runtime.json` commit，更新 `models.json` 的引擎版本、模型 URL、字节数和 SHA-256，再重新构建并完整验证。ComfyUI 升级后重新导出 API Format workflow；模型文件名或目录变化时同步改管线模板。

模型和运行库的授权以各自来源仓库为准，对外分发前单独确认。
