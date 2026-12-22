# 可选的 Mahoujin Python CLI

此工具独立于[纯文档 Skill](../../skills/mahoujin/README.md)，仅在使用这个 CLI 时需要 Python 3.9+ 标准库。以下命令从 `tools/mahoujin-cli/` 运行。`python -B scripts/test_mahoujin.py` 使用本机模拟服务，无需真实凭据。

联机时在环境中设置服务根地址 `MAHOUJIN_URL` 和凭据 `MAHOUJIN_API_TOKEN`。先运行 `python scripts/mahoujin.py pipelines`。确认目标管线、输入契约和资源状态后再按需执行 `generate`，它会真实生成、等待并下载。

## Qwen 文生图 → PNG

```sh
python scripts/mahoujin.py generate --pipeline comfyui-qwen-image-2-1-t2i-gguf-prompt --input examples/comfyui-txt2img.input.json --output-dir ./mahoujin-output/image
```

可编辑 [文生图输入](examples/comfyui-txt2img.input.json) 的 `prompt`、`negative`、`width`、`height`、`seed`。这条管线不接受 `checkpoint` 或参考图。若要继续做 3D，建议主体完整、背景简单；用本次返回的 `files[].path` 中的 PNG 路径替换下方的 `./reference.png`。不会自动创建第二个任务。

## TRELLIS 游戏 3D → GLB

```sh
python scripts/mahoujin.py generate --pipeline comfyui-trellis2-game-3d --image ./reference.png --title crystal-axe-game --output-dir ./mahoujin-output/game
```

适合游戏道具和实时渲染，目标约 2 万面，基础色贴图 1024。首次试用建议选这一档。

## TRELLIS 高精 3D → GLB

```sh
python scripts/mahoujin.py generate --pipeline comfyui-trellis2-image-to-3d --image ./reference.png --title crystal-axe-detail --output-dir ./mahoujin-output/detail
```

适合需要更多细节的源模型，目标约 70 万面，基础色贴图 4096。可能需要更多显存和时间。两档均需 `image` 和 `title`，不是直接从文字生成 3D。`--image` 会上传本地图片（单文件不超过 16 MiB），先确认 `uploadResources > 0`。路径有空格时用双引号包住。

## Stable Audio 音效 → MP3

```sh
python scripts/mahoujin.py generate --pipeline comfyui-stable-audio-sfx --input examples/comfyui-stable-audio-sfx.input.json --output-dir ./mahoujin-output/audio
```

[音效输入](examples/comfyui-stable-audio-sfx.input.json) 使用英文 `prompt`、`negative`（可为空字符串）、`seconds`（1–47 秒）、`seed` 和 `title`。用于音效，不是带歌词的歌曲生成。

## 输入与结果

- `--input` 接收 UTF-8 JSON **输入对象本身**，不包裹 `pipeline`、`input` 或 `maxAttempts`。`--title` 是不带路径和扩展名的短名称。不要传模型路径或工作流 JSON。
- 用 `name` 提交，不用显示别名、资源包名或节点 ID。可加 `--revision` 固定刚查到的版本。
- 记录任务 ID 和 `Idempotency-Key`。下载默认不覆盖同名文件，重复测试可更换输出目录；已有任务可用 `python scripts/mahoujin.py wait JOB_ID` 继续等待或用 `python scripts/mahoujin.py download JOB_ID --output-dir ./mahoujin-output` 重新下载。
