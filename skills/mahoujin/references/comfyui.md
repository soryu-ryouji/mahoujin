# ComfyUI 图像、3D 与音频任务

Mahoujin 使用节点已保存的 **API Format** workflow。普通 ComfyUI 页面导出的 UI Format 不是同一种格式。

## 选择管线

1. 用 `pipelines --kind image`、`pipelines --kind 3d` 或 `pipelines --kind audio` 找到已有管线。
2. 用 `nodes --pipeline <名称>` 确认在线支持节点。
3. 查看管线 `config.workflow` 中的输入和模板占位符，不猜测 checkpoint、LoRA、3D 模型名称。

模板规则：

- 字符串精确等于 `"{{seed}}"`：从任务 input 读取同名字段，并保留数字、布尔或对象类型。
- `"prefix {{prompt}}"`：执行文本插值，只接受字符串、数字或布尔值。
- 缺少占位符要求的 input 字段会在远端提交前失败。
- 大整数 seed 保持 JSON 数字精度，不先转成浮点数。
- 可选 `title` 用于 Dashboard 标题和产物下载文件名；不写 `title` 时，Dashboard 会用 `prompt` 截断后的文本作为展示标题，产物仍沿用 ComfyUI 的原始文件名。`title` 只有被 workflow 写成 `{{title}}` 时才会进入节点图。

任务 input 示例见 `examples/comfyui-txt2img.input.json`。其中 checkpoint 只是占位文本，必须替换为节点实际安装的名称；不要向用户声称该名称一定存在。

## 提交与结果

```bash
python scripts/mahoujin.py generate \
  --pipeline character-image \
  --input examples/comfyui-txt2img.input.json \
  --output-dir ./mahoujin-output
```

用户没有指定管线时使用实际发现的名称，不固定假设为 `character-image`。任务成功后下载所有产物：图像管线是图片或 GIF，3D 管线是 `.glb`、`.ply`、`.spz` 等模型文件，可能同时带预览图。返回实际保存路径。

## 音效管线

`comfyui-stable-audio-sfx` 示例使用 `prompt` 描述材质和动作，`negative` 可为空字符串，`seconds` 为目标秒数，`seed` 为数字，`title` 为文件名前缀。完整输入见 `examples/comfyui-stable-audio-sfx.input.json`。其他工作流的字段和输出格式以实际管线为准。经中心下载音频，不能把示例音效当成歌曲生成能力。

## 参考图与 3D 管线

- 3D 管线通常需要一个 `image` 输入。可以传 `data:image/png;base64,...`，也可以先调 `POST /api/v1/files` 拿 `file:<id>` 再传引用；不要把图片路径或 URL 当成文件名传。
- 同一台 ComfyUI 上常有两个 3D 管线：默认档和 `-game-3d` 游戏档。小游戏、包体敏感的项目优先用游戏档，默认档出的是 60 MB 级高模。
- 生成完的 GLB 仍建议用 `tools/optimize-glb.ps1` 压纹理和几何；这一步不属于 Mahoujin 任务。

只有用户明确要求管理 workflow 时才调用节点 workflow 写入、发现或管线修改接口。API Format workflow 可以执行自定义节点，不能把它当作无副作用的 JSON 上传。
