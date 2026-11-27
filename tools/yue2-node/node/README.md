# YuE2 Windows 节点包

这是一个不依赖 YuE2 Studio 界面的完整节点包，包含 `yue-server`、CUDA 13 运行库、生成与转谱模型，以及 `mahoujin-client`。

## 环境要求

- Windows x64。
- NVIDIA Turing 或更新的显卡，驱动 580 或更新。
- 参考配置为 RTX 4060 8 GB + YuE2-3B-Q6_K。其他显卡先验证显存和生成耗时。
- 不需要安装 YuE2 Studio、Python、CUDA Toolkit 或 Go。
- 解压目录所在磁盘至少保留 10 GiB 可用空间。

当前包使用 `cuda13/ggml-cuda.dll` 和对应 cuBLAS。旧驱动不能靠删除启动参数绕过，需要另行制作匹配旧驱动的运行包。

## 首次部署

将 ZIP 解压到一个不包含中文或特殊权限限制更容易排查的目录，例如 `D:\AI\yue2-node`。路径可以包含空格，启动脚本会对参数加引号。

在该目录打开 PowerShell：

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\verify.ps1
```

完整校验需要读取约 5 GiB 文件。只需要先检查文件是否缺失和大小是否正确时，可运行 `.\verify.ps1 -Quick`。

### 配置节点

```powershell
.\configure.ps1 `
  -ServerUrl 'http://中心服务器IP:8080' `
  -NodeId 'gpu-pc-01'
```

脚本会隐藏提示输入 client token。也可以在当前进程设置 `MAHOUJIN_CLIENT_TOKEN` 后运行，避免把 token 写入命令历史。

每台电脑使用不同的 `NodeId`。`HostId` 默认与节点名相同；如果同一电脑还运行另一个携带 ComfyUI 的 client，两边必须使用相同的物理机 `host_id`，否则 GPU 任务可能并行。

跨网段或自动推断地址不正确时增加：

```powershell
-AdvertiseUrl 'http://本机IP:9100'
```

该命令生成包含 token 的 `mahoujin-client.toml`。默认启用 `auto_pipelines`，Server 首次心跳会自动创建 `yue2-song`，不需要手写 `pipelines`。不要把这个文件复制回公共 ZIP。重复配置会拒绝覆盖，确认覆盖时添加 `-Force`。

### 启动

```powershell
.\start.ps1
```

脚本启动 YuE2 和 client，检查 `/health`，并将日志写入 `logs/`。重复运行不会重复启动本节点已经记录的进程。

仅验证 YuE2 服务而不连接 Mahoujin：

```powershell
.\start.ps1 -ServerOnly
Invoke-RestMethod 'http://127.0.0.1:18087/health'
Invoke-RestMethod 'http://127.0.0.1:18087/props'
```

非默认端口需要同时给 `configure.ps1` 传相同的 `-YuePort`，再给 `start.ps1` 传 `-Port`。

### 网络与防火墙

- `yue-server` 只监听 `127.0.0.1:18087`，无需向局域网开放。
- client 主动向 Server 发起心跳。
- Server 反向访问本机 agent 的 TCP `9100`，目标机防火墙需允许该中心服务器访问。
- 若无法看到节点，先检查 Server 地址、token、心跳日志和 `advertise_url`。

### 停止与更新

确认没有正在生成的任务，然后运行：

```powershell
.\stop.ps1
```

它只停止本节点 `run/` 中记录、且程序路径仍匹配的进程，不会按进程名误杀其他节点。

更新时先停止，保留本机 `mahoujin-client.toml`，再替换程序、模型和脚本。模型更新后必须重新生成并校验 `manifest.json`。

## 模型内容

| 文件 | 用途 |
|---|---|
| `YuE2-3B-Q6_K.gguf` | 歌曲生成主模型 |
| `YuE2-Vae-F32.gguf` | 音频 VAE |
| `nar_lora_joint_v9.safetensors` | 当前 Studio 配置使用的 decoder companion |
| `SheetSage2-Q8_0.gguf` | 录音转谱、翻唱前置能力 |
| `MERT-v2-FullSong-Q8_0.gguf` | SheetSage2 所需的编码器，必须与转谱模型放在同一目录 |

模型与 companion 的授权以各自源仓库为准；对外或商业分发前需要单独确认。具体来源和哈希见 `manifest.json` 与 `licenses/`。

Mahoujin 的 YuE2 Provider 当前面向 `/synth` 歌曲生成；转谱模型虽然随包提供，不代表 Mahoujin 已实现 `/transcribe` 管线。

同一台电脑不要同时运行 ComfyUI 生图和 YuE2 生成等 GPU 重任务。不同电脑之间可以由 Mahoujin 并行调度。

## 复制到其他电脑

整个节点目录可以直接复制到另一台 Windows 电脑，不需要重新安装。每台机器重新运行 `verify.ps1` 和 `configure.ps1`，`NodeId` 必须不同；不要把带 token 的 `mahoujin-client.toml`、`run\`、`logs\` 一起复制。详细步骤见包内 `复制部署说明.md`。
