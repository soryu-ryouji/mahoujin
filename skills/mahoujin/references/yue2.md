# YuE2 音频任务

本 Skill 通过 Mahoujin 的 `yue2` Provider 调用歌曲生成，不需要 YuE2 Studio MCP。示例假设 Server 已完成 Provider 接入、节点在线；YuE2 节点首次上线时 Server 会自动创建默认管线 `yue2-song`，其他名称以 `pipelines` 实际返回为准。

## 管线与输入

管线 `config` 保存固定默认参数，任务 `input` 保存本次覆盖值。项目 HTTP Provider 将两者深度合并为 YuE2 请求，缺省 `output_format` 为 `mp3`。

可复用管线示例见 `examples/yue2-song.pipeline.json`，任务输入见 `examples/yue2-song.input.json`。不要修改管线来满足一次性要求，优先在 input 中覆盖。

常用输入：

| 字段 | 说明 |
|---|---|
| `title` | 可选，仅用于任务中心展示和音频下载文件名；不会发送给 YuE2，省略时显示管线名 |
| `style` | YuE2 直接读取的英文风格描述 |
| `lyrics` | 实际演唱的歌词和英文段落标签 |
| `seed` | 声学随机种子；省略或负数表示随机 |
| `lm_seed` | 作曲随机种子；需要复现时与 seed 一起记录 |
| `duration` | 目标秒数，可放在管线默认值或任务 input |
| `cot` | `full`、`melody` 或 `off`，由管线固定 |
| `output_format` | 通常由管线固定为 `mp3`，避免每次任务改变格式 |

## 给 AI 的创作规则

### style

- 用英文写 12～50 个单词，以逗号分隔描述项。
- 顺序：演唱语言 → 具体曲风 → 人声或 instrumental → 乐器与质感 → 情绪/旋律 → BPM。
- 例如：`Mandarin, warm city pop, gentle expressive female voice, electric piano, clean guitar, rounded bass, nostalgic yet hopeful, 92 BPM`。
- 写具体的乐器、声线和节奏，不写“大师级”“震撼”“好听”等质量评价。
- 不写“请生成”“应该更加”等命令，不放歌名、歌词或段落说明。
- 用户明确指定的语言、人声性别、乐器、排除项和 BPM 必须保留。

### lyrics

- 只写需要唱出的文字，不写制作说明、乐器提示或演唱指令。
- 段落标签使用英文方括号并独占一行，例如 `[Intro]`、`[Verse 1]`、`[Pre-Chorus]`、`[Chorus]`、`[Bridge]`、`[Instrumental Break]`、`[Outro]`。
- 段落之间留空行；主歌通常 4～8 行，副歌按真实歌曲结构重复。
- 相邻行的音节数量尽量接近，避免某一行被 rushed。
- 歌词使用用户要求的语言；标签仍用英文。
- 双人歌曲在 style 中描述两位歌手，不编造模型不支持的歌手标签。

## 提交

```bash
python scripts/mahoujin.py generate \
  --pipeline yue2-song \
  --input examples/yue2-song.input.json \
  --output-dir ./mahoujin-output
```

默认一次生成一首，即 `lm_batch_size = 1`、`synth_batch_size = 1`。需要多个不同结果时明确用户要求，再创建对应数量的任务；不要以网络重试为理由生成多个任务。

成功后返回 MP3 或管线指定的其他音频文件。建议在 input 里提供 `title`，否则产物会保留 `yue2-<远端任务ID>` 这类技术文件名。失败时报告任务 `error`，不擅自更改风格、歌词或 seed 重试。需要复用时保存任务 ID、input、实际 seed 和产物路径。

官方 YuE2 Studio 的写作资源可作为额外参考：<https://github.com/timoncool/YuE2-Studio/blob/main/docs/mcp-skill.md>。调用 Mahoujin 时不要求安装或启动 Studio MCP。
