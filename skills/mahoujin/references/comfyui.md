# 内置管线的 HTTP 请求体示例

以下均为 `POST /api/v1/jobs` 的完整 JSON 请求体示例。个人令牌、上传和下载方式见 [HTTP 接口参考](api.md)。示例中的文件引用需换成当前账户上传后获得的 `reference`。仅在用户要求生成时选用对应示例。提交前必须查询 `GET /api/v1/pipelines`，以当前 `name`、`inputSchema`、`outputs` 和资源状态为准。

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

## 千问音色设计 → FLAC

```json
{
  "pipeline": "comfyui-qwen3-tts-design",
  "input": {
    "text": "欢迎来到星光小镇。穿过前面的石桥，就能看到山顶的灯塔。",
    "instruct": "成年女性，普通话清晰，声音温暖自然，像在给旅人指路。",
    "language": "Chinese",
    "seed": 42,
    "title": "guide-design"
  }
}
```

音色设计不需要录音。`text` 只填台词，`instruct` 描述音色、语气和语速。长剧本按句拆分。如果要在后续对白中保持同一角色音色，请使用以下参考配音流程，而不是每次重新设计。

## 千问参考配音 → FLAC

```json
{
  "pipeline": "comfyui-qwen3-tts-clone",
  "input": {
    "ref_audio": "file:file_abc",
    "ref_text": "欢迎来到星光小镇。穿过前面的石桥，就能看到山顶的灯塔。",
    "text": "太阳快落山了，我们去看看海边的晚霞吧。",
    "language": "Chinese",
    "seed": 43,
    "title": "guide-001"
  }
}
```

只使用自有或已获授权的声音。推荐 5–15 秒无音乐、无混响的单人 WAV 或 FLAC。确认 `uploadResources > 0`，将录音通过 `POST /api/v1/files` 上传，`ref_audio` 填返回的完整 `reference`。如果使用音色设计产物，先鉴权下载实际 FLAC 再上传，不能直接传产物 ID。`ref_text` 要与录音逐字对应；`text` 才是新台词。后续可复用同一个 `reference` 和逐字稿。

两种配音均使用 Qwen3-TTS 1.7B，输出无损 FLAC。`language` 为目标语言（例如 `Chinese`、`Japanese`、`English`、`Auto`），`seed` 为 0–4294967295 的整数，`title` 不带路径或扩展名。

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
