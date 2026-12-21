# 在多台 Client 复用 ComfyUI 管线

优先使用 [Server 资源目录](../../../docs/server-catalog.md)：将 [server-catalog.toml](server-catalog.toml) 和 `pipelines/` 放到中心，在 Client 参考 [server-target.toml](server-target.toml) 配置首次装机。链接固定到 GitHub Release / 提交、Hugging Face 提交和 PyPI wheel，未包含模型本体、凭据或任务素材。 `resource.example.toml` 用于手动部署。需要在多台 Client 之间直传时，按[局域网部署指南](../../../docs/lan-deployment.md)配置 [lan-source.toml](lan-source.toml) 和接收端。`models.sha256` 仅供人工核对；直传索引以源机实际文件为准。

| 管线 | 权重 | 主要产物 |
|---|---|---|
| `comfyui-qwen-image-2-1-t2i-gguf-prompt` | Qwen Image 2.1 GGUF，3 个文件，约 10.42 GiB | PNG |
| `comfyui-trellis2-game-3d` | TRELLIS.2，5 个文件，约 8.34 GiB | GLB，目标 2 万面 |
| `comfyui-trellis2-image-to-3d` | 与游戏版共用全部权重，不必重复复制 | GLB，目标 70 万面 |
| `comfyui-stable-audio-sfx` | Stable Audio Open 1.0，2 个文件，约 5.35 GiB | MP3 音效 |

## 给在线 Client 部署

Server 清单只定义包和 `depends_on`，不填写机器信息。连接 Server 后，在 Web 的「客户端」页找到要安装的机器。新机器运行 Qwen 时只选 `qwen-image-2.1-nvidia`，自动包含 `comfyui-nvidia`、`comfyui-gguf`、`qwen-image-2.1`。需要整套四条管线时选 `all-nvidia`。确认目标本机已核对并授权 `runtime_sha256`、`plugin_python` 和 `plugin_pins`。Client 会在首次启动前安装 ComfyUI-GGUF 和两个离线 wheel，再检查 `UnetLoaderGGUF`。已有环境和插件时直接选 `qwen-image-2.1`；其他两组管线也不需要该包。详见[插件与依赖安装](../../../docs/server-catalog.md#3-自动安装自定义节点和-python-依赖)。

## 手工部署

1. 参考[组件部署](../../../docs/deploy.md)准备环境。样例使用 ComfyUI 0.37.0，Qwen 还需要 ComfyUI-GGUF 的 `UnetLoaderGGUF`。在授权允许的前提下，从可信来源准备所选管线的权重。清单按管线分组，路径相对于 `ComfyUI/models/`。
2. 校验模型文件，确认 ComfyUI 的 `/object_info` 中有工作流所需的节点及模型选项。不要只凭同名文件判断版本，也不要直接覆盖已有的不同版本。
3. 将 `pipelines/` 放到目标机 Client 的 TOML 旁。参考 [resource.example.toml](resource.example.toml) 在对应资源中设置 `pipeline_files`，只保留依赖齐备的管线。同一实例不要重复声明资源。保留本机身份、凭据及[启动配置](../../README.md#随-client-启动本机资源)。
4. 等在途任务结束，重启 Client。通过中心 `GET /api/v1/pipelines` 检查 `onlineResources`，需要参考图时检查 `uploadResources`。同名管线应使用完全相同的定义和说明，见[多机共享规则](../../../contracts/pipelines.md#本地和多机共享)。正式使用前分别跑小任务验证产物；健康检查不执行推理。

## 校验完整模型集

Linux 或 Git Bash：在 `ComfyUI/models/` 目录执行 `sha256sum -c /path/to/models.sha256`。Windows PowerShell 在本示例目录执行（按实际情况修改模型根目录）：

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

完整校验会读取约 24.11 GiB，不应在心跳中执行。哈希只用于与这份样例比对，不代表厂商签名或分发许可。
