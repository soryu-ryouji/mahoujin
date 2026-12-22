# 音效管线（Stable Audio Open 1.0）

`comfyui-stable-audio-sfx` 通过 ComfyUI 将文字转换为音效。Server 从[管线 JSON](../../server/deploy/assets/comfyui/pipelines/audio/stable-audio-sfx.pipeline.json)读取定义。在 Web 为在线 Client 分配 `stable-audio-nvidia`，已有 ComfyUI 的机器可选 `stable-audio`。见[选包说明](../../server/deploy/assets/comfyui/README.md)。

## 模型

| 文件 | 位置 | 大小 |
|---|---|---|
| `stable-audio-open-1.0.safetensors` | `ComfyUI/models/checkpoints/` | 4.52 GB |
| `t5-base.safetensors` | `ComfyUI/models/text_encoders/` | 850 MB |

来源：`Comfy-Org/stable-audio-open-1.0`、`ComfyUI-Wiki/t5-base`。

## 提交

通过 [Mahoujin HTTP API](../../skills/mahoujin/references/api.md) 提交 `POST /api/v1/jobs`。`pipeline` 为 `comfyui-stable-audio-sfx`，`input` 可用 [test.input.json](test.input.json) 的内容。参见[完整请求体示例](../../skills/mahoujin/references/comfyui.md#stable-audio-音效--mp3)。

input 字段：

| 字段 | 说明 |
|---|---|
| `prompt` | 英文音效描述，写材质和动作，例如 `glass bottle breaking on concrete, close mic` |
| `negative` | 排除项，可空字符串 |
| `seconds` | 目标时长（1～47 秒），短音效可用 1～2 秒 |
| `seed` | 随机种子，数字 |
| `title` | 产物文件名前缀 |

## 输出限制

- 只能出 **mp3(320k) / flac / opus**：ComfyUI 的 `SaveAudioAdvanced` 没有 wav 选项。
  Godot、Unity 都能直接导入 mp3；需要无损或采样级对齐时再离线转 wav。
- 44.1 kHz 立体声，`seconds` 只是目标长度，实际会多出一点（模型自行收尾 + mp3 帧对齐）。
- 生成耗时：1.5 秒音效约 5 秒，接近实时。

## 校验脚本

`run_workflow.py` 可以绕过中心直接在本机 ComfyUI 上跑 workflow，用于改完
workflow 后先自测：

```powershell
python tools/sfx/run_workflow.py `
  --workflow tools/sfx/comfyui-stable-audio-sfx.workflow.json `
  --input tools/sfx/test.input.json
```

## 授权

Stable Audio Open 1.0 使用 Stability AI Community License：年收入低于 100 万美元
可免费商用，超过需企业授权。商业发行前确认。
