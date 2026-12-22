# Mahoujin Client 自动更新

## 首次部署

1. 用仓库根目录的 `tools/build.ps1` 或 `tools/build.sh` 构建 Server、Web 和 Client。每台执行机部署同目录的 `mahoujin-client.exe` 与 `updater.exe`。Linux 和 macOS 使用无扩展名的程序。普通构建和正式发布均内嵌 [client/version.toml](../client/version.toml) 的版本，可用 `mahoujin-client --version` 查看；不需要向执行机复制版本配置。每个运行实例独占自己的可写安装目录。
2. 在 Client 配置中填写 `server_url` 和 Server 的 `client_token`，将 `updater` 放在 Client 主程序旁并正常启动。无需同步密钥、目录公钥或更新公钥。控制台“客户端”页会显示版本和平台。`--once` 不自动安装更新。
3. 下载和心跳都使用节点 token。Client 信任所配置的 Server 提供的更新清单，SHA-256 只校验下载内容与清单是否一致。请保护 Server 的发布目录，并使用可信网络或 HTTPS。

## 发布新版本

每次发布新版本只修改一次 [client/version.toml](../client/version.toml) 中的 `version`。不要修改构建脚本、运行配置或发布命令来指定版本。所有平台使用同一版本，重试和发布其他平台不会自动递增。

在构建机的 `client` 目录执行。`$out` 指向 Server 实际 `data_dir` 下的 `client-updates`，也可以先用本机暂存目录。下面示例适用于 Server 的配置文件和数据目录位于仓库的 `release` 下。

```powershell
$out = '..\release\data\client-updates'
go run ./cmd/client-release -platform windows-amd64 -out $out
```

命令构建指定平台的 Client，将版本号写入程序，先写二进制，最后替换清单。发布版本使用三个递增比较的整数字段，如 `1.0.4`、`1.1.0`。同一平台的发布目录只接受更高版本。旧命令的 `-version` 只能核对配置，一旦不一致即拒绝发布。发布其他平台时更换 `-platform`，例如 `linux-amd64` 或 `darwin-arm64`。省略该参数时采用构建机平台。

```text
<data_dir>/client-updates/
└── windows-amd64/
    ├── <SHA-256>.bin
    └── latest.json
```

如使用暂存目录，将平台目录复制到 Server，先复制文件，再原子替换 `latest.json`。Server 和 Client 均无需手动重启。移走清单可以停止后续分发，已经进入安装阶段的机器会继续本次安装。Server 只提供当前清单指定的文件。`client-release` 成功发布后，在指定的 `-out` 目录内按平台保留当前和上一次清单对应的二进制，清理更早且文件名与 SHA-256 一致的 `.bin`。需要长期留存的版本请事先另行归档。若只在暂存目录发布，手动复制到 Server 后仍需自行管理 Server 端旧文件。不要并发发布同一平台。更新清单只包含平台、版本、文件大小及 SHA-256。旧清单的空 `signature` 仍可读取；非空签名无法验证，不会作为普通更新安装。如使用过带签名的旧发布，请先归档旧清单并从可信源码重新发布更高版本。Client 不接受任意下载地址、远程命令、降级或超过 128 MiB 的包。

### 核对版本

`mahoujin.exe`、`mahoujin-client.exe` 和 `updater.exe` 均支持 `--version`。Client 主程序、同批构建的 updater 和更新清单共用 `client/version.toml`；已部署的 updater 不会随主程序自动升级。正式分发使用上面的 `client-release`。Server 版本独立，在 `server/` 下构建时指定 `-ldflags "-X main.version=<版本>"`。Web 版本取自 `web/package.json`，更新时同步 `package-lock.json`，构建后可将鼠标悬停在控制台左上角的 Mahoujin 标志上查看。

验证升级时，等到 Client 从 `verifying` 转为 `idle`，再确认版本、在线资源及管线路由。首次领取资源配置会重建执行会话，但不会重置此次更新验证。

## 运行和排查

- 下载在后台执行，原 Client 继续心跳并接单。长度或哈希校验失败时保留原版，控制台标注失败，一分钟后重试。检查本机日志、下载文件、安装目录写权限和 updater。
- 更新准备完成后资源暂停接单，已发布管线保留。等待中的任务可以分配给其他匹配机器。运行中的任务、未确认的远端槽位或关联主机锁会阻止重启，先核实实际任务状态。
- updater 再次校验程序，备份现有程序，继承启动参数、工作目录和环境。只替换 Client 主程序。配置、管线文件及 updater 本身保持原样。
- 新程序必须在 45 秒内以正确版本完成启动和首次心跳确认，期间保持暂停接单。无法启动、版本不符或超时会还原原程序并重新启动。失败版本记录在 `updates/failed-version`，发布更高版本即可继续升级。该检查不覆盖所有上游服务的业务健康。
- updater 生成校验副本后先移除下载副本，再备份原程序。正常更新或回滚后移除本次暂存目录。Client 正常启动和更新确认时检查 `updates/attempt-<数字>`，仅清理超过 7 天的废弃下载和已确认更新；未确认的回滚备份、未知文件和 `failed-version` 不在清理范围内。
- 通过进程管理器运行时，避免在正常更新退出时同时拉起第二个实例。首次部署和更换 updater 需要本地操作。
