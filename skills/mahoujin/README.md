# Mahoujin Skill

这是一个纯文档内网 Skill：AI 按文档通过固定 Server URL 调用 Mahoujin，无需安装专用客户端、模型或 GPU。Server URL 和管理 API token 统一写在 `SKILL.md` 中，参考文档沿用这份配置，不读取环境变量。

## 接入与更新

1. 将整个 `mahoujin` 文件夹放入 Agent 的技能目录。常见位置是 `~/.agents/skills/mahoujin/`，Windows 对应 `%USERPROFILE%\.agents\skills\mahoujin\`；该目录下应直接包含 `SKILL.md`。
2. 不需要填写连接配置或设置环境变量。重新加载 Skill 后即可使用。
3. 更新时以仓库中的 `skills/mahoujin/` 为源，完整同步并替换安装目录，避免混用不同版本的入口和参考文档。
4. 先做只读检查：**“用 Mahoujin 列出在线管线，不要创建任务。”**

## 使用示例

- “用 Mahoujin 生成一把蓝色水晶斧，完整入镜，纯白背景，保存 PNG。”
- “把我提供的 `reference.png` 转成适合游戏的带贴图 GLB。”
- “生成两秒拾取金币的音效，下载 MP3。”
- “设计温柔的女声，朗读‘欢迎来到星光小镇’，下载 FLAC。”
- “用我上传的授权录音和逐字稿作为参考，朗读新台词。”

生成会使用服务端计算资源，只上传允许分享的参考图或录音。等待中断时，把原任务 ID 交给 AI 继续查询，不要重新生成。

**分发时**只提供仓库中的这个文档目录并保留 `references/`，不要复制个人安装目录。当前目录包含固定内网连接配置，仅限已授权的内网用户，不要发布到公网或公开包仓库。原生管理 token 不提供按用户隔离的权限，联机试用应使用隔离环境或受限网关。

[Agent 入口](SKILL.md) · [HTTP API](references/api.md) · [请求示例](references/comfyui.md)
