# 局域网中心缓存加速

[Server 资源目录](server-catalog.md) 决定每台机器的分配、管线和文件版本。Client 可以为其他执行机提供相同摘要的已安装文件。首台机器可直接从 Server 安装。

## 1. 开启可选缓存

已安装中心资源包的 Client 在自己的 `[client]` 中设置 `share_cache = true`。希望从它加速的 Client 在 `[client]` 设置 `accept_from = ['gpu-a']`。`gpu-a` 是可信副本的 `client_id`，不是地址，也不是装机目标。未配置时直接从 Server 下载。

Server 只向本次分配的目标和匹配的可信副本发放短期票据。镜像只接受最近 35 秒内确认的授权和已装清单内的文件 SHA-256，单段 HTTP Range 最大 32 MiB，不接受路径。管线 JSON 仍从中心获取。副本不可用时回到 Server；混合下载摘要不符会丢弃损坏分片，从中心重新下载。不向副本发送中心凭据。请使用 HTTPS 或可信加密网络。

## 2. 可共享内容

将权重的 HTTPS 上游链接、相对路径和 SHA-256 写入中心目录。模型限 `models/` 下 `checkpoints`、`diffusion_models`、`unet`、`vae`、`clip`、`text_encoders`、`clip_vision`、`loras`、`controlnet`、`background_removal`、`embeddings` 和 `upscale_models` 中的 `.safetensors`、`.gguf`。`models/qwen-tts/` 例外：只允许 [Qwen3-TTS 指定子目录和文件名](../contracts/bundle/bundle.go)，包括权重、分词器、配置、词表和 `merges.txt`；不开放通用 JSON、文本或 Python 文件。公共素材限 `input/shared/` 下获准的图片和音频格式。用户素材、历史产物和凭据不共享。

## 3. 部署、验证与回退

管理员在 Web 为在线 Client 选择管线包。Server 递归锁定并下发完整集合，Client 复用已校验的文件，同路径不同内容拒绝覆盖。在途任务完成、无保留槽或主机锁后才允许切换。未进入激活前可取消。重连按原身份续传。

回退需在中心恢复可信的旧目录版本，重新选择原包；要撤下旧管线可选择“替换分配”。替换或清空不会删除模型、插件、归档及历史文件，也不会终止正在运行的 ComfyUI。不能靠本地改配置、替换 `active.json` 或恢复旧工作流目录使管线重新上线。请在更换可执行代码前停机备份。
