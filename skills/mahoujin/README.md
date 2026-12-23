# Mahoujin Skill

这个纯文档 Skill 通过 [固定内网地址](SKILL.md#连接) 调用 Mahoujin，无需安装专用客户端、模型或 GPU。每位用户在自己的设备上配置个人令牌。同一账户的 Web、Agent 和 CLI 可以共用任务历史，也可以分别签发令牌，方便单独撤销。

## 接入与更新

1. 将整个 `mahoujin` 文件夹放入 Agent 的技能目录。常见位置是 `~/.agents/skills/mahoujin/`，Windows 对应 `%USERPROFILE%\.agents\skills\mahoujin\`；该目录下应直接包含 `SKILL.md`。
2. 请管理员在 Web 的「用户管理」中为你的账户签发个人令牌，通过安全渠道领取。仅在可信内网或加密组网中连接该 HTTP 服务。
3. 在启动 Agent 的环境里设置 `MAHOUJIN_API_TOKEN`，重新启动 Agent 以加载变量。不要把令牌贴进对话、提交到仓库或保存到共享机器的系统级环境变量。
4. 先做只读检查，例如 **“用 Mahoujin 确认我的用户名并列出在线管线，不要创建任务。”**

在 PowerShell 7 中可以用以下命令隐藏输入。设置后从同一终端启动 Agent，使它继承当前进程的环境变量。

```powershell
$env:MAHOUJIN_API_TOKEN = Read-Host '请输入个人令牌' -MaskInput
```

升级旧版时，管理员应先撤销旧的共享凭据。完整替换安装目录里的入口和参考文档，移除旧副本。此前的无归属任务由管理员保管，个人账户不会自动继承。

## 使用示例

- “用 Mahoujin 生成一把蓝色水晶斧，完整入镜，纯白背景，保存 PNG。”
- “把我提供的 `reference.png` 转成适合游戏的带贴图 GLB。”
- “生成两秒拾取金币的音效，下载 MP3。”
- “设计温柔的女声，朗读‘欢迎来到星光小镇’，下载 FLAC。”
- “用我上传的授权录音和逐字稿作为参考，朗读新台词。”

生成会使用服务端计算资源，只上传允许分享的参考图或录音。等待中断时，把原任务 ID 交给 AI 继续查询，不要重新生成。

**分发时**只提供仓库中的这个文档目录并保留 `references/`，不要复制个人安装目录。当前目录包含内网地址，仅限已授权的内网用户，不要发布到公网或公开包仓库。

[Agent 入口](SKILL.md) · [HTTP API](references/api.md) · [请求示例](references/comfyui.md)
