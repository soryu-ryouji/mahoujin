# ComfyUI 图像任务

Mahoujin 使用节点已保存的 **API Format** workflow。普通 ComfyUI 页面导出的 UI Format 不是同一种格式。

## 选择管线

1. 用 `pipelines --kind image` 找到已有管线。
2. 用 `nodes --pipeline <名称>` 确认在线支持节点。
3. 查看管线 `config.workflow` 中的输入和模板占位符，不猜测 checkpoint、LoRA 或模型名称。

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

用户没有指定管线时使用实际发现的名称，不固定假设为 `character-image`。任务成功后下载所有图片或 GIF 产物，返回实际保存路径。

只有用户明确要求管理 workflow 时才调用节点 workflow 写入、发现或管线修改接口。API Format workflow 可以执行自定义节点，不能把它当作无副作用的 JSON 上传。
