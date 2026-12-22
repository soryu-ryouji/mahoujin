# 内置管线的 HTTP 请求体示例

以下均为 `POST /api/v1/jobs` 的完整 JSON 请求体示例，不是命令。固定连接、请求头、上传和下载方式见 [HTTP 接口参考](api.md)。仅在用户要求生成时选用对应示例；提交前必须查询 `GET /api/v1/pipelines`，以当前 `name`、`inputSchema`、`outputs` 和资源状态为准，不能只凭静态示例创建任务。

## Qwen 文生图 → PNG

```json
{
  "pipeline": "comfyui-qwen-image-2-1-t2i-gguf-prompt",
  "input": {
    "prompt": "A single blue crystal axe, full object in frame, three-quarter view, clean white background, game prop concept art",
    "negative": "blurry, cropped, watermark",
    "width": 1024,
    "height": 1024,
    "seed": 12345
  }
}
```

不接受 `checkpoint` 或参考图。`negative` 可为空字符串，宽高建议取 16 的倍数且总像素约 100 万，`seed` 为非负整数。

## TRELLIS.2 游戏 3D → GLB

```json
{
  "pipeline": "comfyui-trellis2-game-3d",
  "input": {"image": "file:file_abc", "title": "crystal-axe-game"}
}
```

适合游戏道具和实时渲染，目标约 2 万面，基础色贴图 1024。

## TRELLIS.2 高精 3D → GLB

```json
{
  "pipeline": "comfyui-trellis2-image-to-3d",
  "input": {"image": "file:file_abc", "title": "crystal-axe-detail"}
}
```

适合离线加工、需要更多细节的高精模型，目标约 70 万面，基础色贴图 4096。通常需要更多时间和显存，产物不适合直接作为轻量游戏资产。

两档都需要一张参考图。将 `file:file_abc` 换成上传响应的 `reference`，也可使用内联图片。`title` 使用不带路径或扩展名的短名称。若用户已要求从文字生成模型，可以先生成图片，取实际 PNG 字节作为第二个任务的参考图；产物 ID 不是输入文件引用。每个任务使用独立的幂等键。

## Stable Audio 音效 → MP3

```json
{
  "pipeline": "comfyui-stable-audio-sfx",
  "input": {
    "prompt": "coin pickup, bright metallic chime with a short sparkle tail",
    "negative": "",
    "seconds": 2,
    "seed": 12345,
    "title": "coin"
  }
}
```

用英文描述声音来源、材质和动作。`seconds` 为 1–47 秒的数值，实际时长可能略有偏差；`seed` 为非负整数。该管线用于音效，不用于生成带歌词的歌曲。
