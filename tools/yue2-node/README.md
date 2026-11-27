# YuE2 完整离线节点包制作

从一台已经安装并验证过 YuE2 Studio 的 Windows + NVIDIA 机器提取固定版本运行库，复用或下载完整模型，构建 `mahoujin-client`，最后生成目录、ZIP 和逐文件 SHA-256 清单。

## 当前固定配置

- Windows x64，CUDA 13，NVIDIA 驱动 580 或更新。
- `yue2.cpp` commit：`892b9b0311512a1c45e42d6403881d17a991b87c`。
- 主模型：YuE2-3B-Q6_K。
- 包含 VAE、decoder companion、SheetSage2 和 MERT。
- 不包含 Studio 桌面程序、曲库、用户数据或真实 token。

## 首次获取运行库与模型

发布页：<https://github.com/timoncool/YuE2-Studio/releases>。下载 `YuE2.Studio_5.0.0_x64-setup.exe` 或 portable ZIP。运行库在安装包的 `resources\yue2-cpp`，不安装 Studio 也可以直接用 7-Zip 提取：

```powershell
7z x 'C:\Users\ryouji\Downloads\YuE2.Studio_5.0.0_x64-setup.exe' `
  '-oD:\Tools\YuE2 Studio' 'resources\yue2-cpp\*' -y
Get-Content 'D:\Tools\YuE2 Studio\resources\yue2-cpp\runtime.json'
```

`runtime.json` 的 `commit` 必须与 `models.json` 的 `engine.commit` 一致。

Studio 不自带 cuBLAS/cudart。打包脚本从 `-CudaRuntimeDirectory`、`CUDA_PATH\bin` 或已安装的 CUDA 13 Toolkit 中补齐这三个 DLL；只装了 ComfyUI 的机器可以指向 PyTorch 自带的 CUDA 库：

```powershell
'D:\Tools\ComfyUI\python_embeded\Lib\site-packages\torch\lib'
```

模型共五个，URL、字节数和 SHA-256 固定在 `models.json`。可以提前下载到缓存目录（支持 `.part` 续传），打包时用 `-ModelDirectory` 复用；缺文件时脚本按 `models.json` 下载，网络不通 Hugging Face 时加 `-HuggingFaceMirror 'https://hf-mirror.com'`。

## 制作

在仓库根目录运行：

```powershell
.\tools\yue2-node\package.ps1 `
  -StudioRoot 'F:\Tools\YuE2 Studio' `
  -ModelDirectory 'D:\Tools\yue2-models' `
  -CudaRuntimeDirectory 'D:\Tools\ComfyUI\python_embeded\Lib\site-packages\torch\lib'
```

只使用 Studio 内置模型目录时省略 `-ModelDirectory`；CUDA 库在 `CUDA_PATH` 或 CUDA 13 Toolkit 里时省略 `-CudaRuntimeDirectory`。默认输出：

```text
release/yue2-node-windows-x64-cuda13-full/
release/yue2-node-windows-x64-cuda13-full.zip
release/yue2-node-windows-x64-cuda13-full.zip.sha256
```

自定义路径：

```powershell
.\tools\yue2-node\package.ps1 `
  -StudioRoot 'D:\Tools\YuE2 Studio' `
  -OutputDirectory 'D:\Packages\yue2-node'
```

只生成目录、不压缩时添加 `-NoZip`。为避免旧文件混入，输出目录或 ZIP 已存在时脚本会停止，不会自动删除或覆盖。

## 素材获取规则

1. 优先从 `-ModelDirectory` 指定的缓存目录复制。
2. 其次从 `<StudioRoot>\data\models\yue2-cpp` 复制。
3. 本机缺少某个模型时，从 `models.json` 固定的 Hugging Face URL 下载；`-HuggingFaceMirror` 可以把域名换成镜像。
4. 下载使用 curl，保留 `.part` 文件供重试续传。
5. 每个模型都必须匹配清单中的字节数和 SHA-256，否则停止打包。
6. 最终 `manifest.json` 还记录所有运行库、脚本和 client 的哈希。

制作机需要 Go 和 curl；从安装包提取运行库时需要 7-Zip，已安装 Studio 时不需要。目标机不需要任何构建工具。首次制作至少准备约 16 GiB 磁盘余量（模型缓存、目录和 ZIP），模型体积较大，建议制作一次后通过局域网分发。

## 验证与发布

```powershell
# 检查脚本语法和包完整性
.\release\yue2-node-windows-x64-cuda13-full\verify.ps1

# 在备用端口做不生成音频的启动测试
.\release\yue2-node-windows-x64-cuda13-full\start.ps1 -ServerOnly -Port 18187
Invoke-RestMethod 'http://127.0.0.1:18187/health'
.\release\yue2-node-windows-x64-cuda13-full\stop.ps1
```

然后在至少一台未安装 Studio 的目标机上按包内 `README.md` 验证。只有健康检查通过并不代表模型能够生成；正式批量部署前还应完成一次短音频生成和产物回传测试，并确保同机没有其他 GPU 重任务。

需要更新引擎、模型或支持其他 CUDA 版本时，不要直接替换包内文件：先更新 `models.json` 中的固定版本、URL、大小和哈希，再重新制作并完整验证。
