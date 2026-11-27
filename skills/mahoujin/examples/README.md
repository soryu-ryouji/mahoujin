# 示例

- `yue2-song.pipeline.json`：管理员创建 YuE2 音频管线时使用的完整请求体。
- `yue2-song.input.json`：提交 `yue2-song` 任务时的 input 对象。
- `comfyui-txt2img.input.json`：ComfyUI 图像任务的 input 对象，checkpoint 必须按节点实际安装修改。

`generate` 和 `submit` 的 `--input` 接收 **input 对象本身**，不是包含 `pipeline` 和 `maxAttempts` 的完整任务请求。

运行示例前先检查实际管线和节点；不要为了运行示例而假定 YuE2 接入或 ComfyUI 模型已经存在。
