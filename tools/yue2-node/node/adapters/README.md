# YuE2 adapters

将需要在该节点使用的 YuE2 LoRA / LoKr 文件放在这里，然后重启 `yue-server`。

启动参数会把此目录传给 `--adapters`。空目录不影响默认生成。新增文件不属于基础离线包，校验时也不会被 `manifest.json` 覆盖。
