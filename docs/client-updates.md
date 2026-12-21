# Mahoujin Client 自动更新

## 首次部署

1. 用仓库根目录的 `tools/build.ps1` 或 `tools/build.sh` 构建 Server、Web 和 Client。每台执行机部署同目录的 `mahoujin-client.exe` 与 `updater.exe`。Linux 和 macOS 使用无扩展名的程序。普通构建的初始版本为 `0.0.0`，可用 `mahoujin-client --version` 查看。每个运行实例独占自己的可写安装目录。
2. 在构建机进入仓库的 `client` 目录，执行下列命令一次。私钥应存放在只有发布人能访问的目录并妥善备份。不要将它放进仓库、Server 数据目录或 Client 安装目录。

```powershell
Set-Location client
$key = Join-Path $HOME 'mahoujin-signing.ed25519'
go run ./cmd/client-release -init-key -key $key
```

3. 将命令输出的整行 `update_public_key = "..."` 放进每台执行机 `mahoujin-client.toml` 的顶层，在第一个 `[[resources]]` 之前。正常启动 Client，控制台“客户端”页会显示版本和平台。无需单独启动 updater。不配置公钥或使用 `--once` 时不会自动安装。
4. Server 和 Client 之间使用可信网络或 HTTPS，下载和心跳都使用原来的 Client token。公钥固定在本机，Server 无法通过心跳修改它。

## 发布新版本

在构建机的 `client` 目录执行。`$out` 指向 Server 实际 `data_dir` 下的 `client-updates`，也可以先用本机暂存目录。下面示例适用于 Server 的配置文件和数据目录位于仓库的 `release` 下。

```powershell
$key = Join-Path $HOME 'mahoujin-signing.ed25519'
$out = '..\release\data\client-updates'
go run ./cmd/client-release -key $key -version 1.0.1 -platform windows-amd64 -out $out
```

命令构建指定平台的 Client，将版本号写入程序，签名后先写二进制，最后替换清单。发布版本使用三个递增比较的整数字段，如 `1.0.2`、`1.1.0`。同一平台的发布目录只接受更高版本。发布其他平台时更换 `-platform`，例如 `linux-amd64` 或 `darwin-arm64`。省略该参数时采用构建机平台。

```text
<data_dir>/client-updates/
└── windows-amd64/
    ├── <SHA-256>.bin
    └── latest.json
```

如使用暂存目录，将平台目录复制到 Server，先复制文件，再原子替换 `latest.json`。Server 和 Client 均无需手动重启。移走清单可以停止后续分发，已经进入安装阶段的机器会继续本次安装。Server 只提供当前清单指定的文件，过期的二进制可以自行归档。签名覆盖用途、平台、版本、文件大小及 SHA-256。Client 不接受任意下载地址、远程命令、降级或超过 128 MiB 的包。

## 运行和排查

- 下载在后台执行，原 Client 继续心跳并接单。验签、长度或哈希校验失败时保留原版，控制台标注失败，一分钟后重试。检查本机日志、公钥、下载文件、安装目录写权限和 updater。
- 更新准备完成后资源暂停接单，已发布管线保留。等待中的任务可以分配给其他匹配机器。运行中的任务、未确认的远端槽位或关联主机锁会阻止重启，先核实实际任务状态。
- updater 再次校验程序，备份现有程序，继承启动参数、工作目录和环境。只替换 Client 主程序。配置、凭据、管线文件及 updater 本身保持原样。
- 新程序必须在 45 秒内以正确版本完成启动和首次心跳确认，期间保持暂停接单。无法启动、版本不符或超时会还原原程序并重新启动。失败版本记录在 `updates/failed-version`，发布更高版本即可继续升级。该检查不覆盖所有上游服务的业务健康。
- 通过进程管理器运行时，避免在正常更新退出时同时拉起第二个实例。首次部署和更换 updater 或公钥需要本地操作。
