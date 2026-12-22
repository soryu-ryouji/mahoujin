<#
.SYNOPSIS
构建 Mahoujin 的部署产物。

.DESCRIPTION
默认构建 web、server 和 client。用 -p（--platform）只构建需要的部分，例如只更新前端。
前端依赖只在 node_modules 缺失，或 package.json / package-lock.json 比已安装版本新时安装；
需要强制重装时加 -ForceInstall。

.PARAMETER OutputPath
产物输出目录，相对路径按当前终端目录解析。

.PARAMETER Platform
要构建的组件：all（默认）、web、server、client。可组合，例如 web 或 server,client。
简写 -p；旧的 -Components 仍可作为别名使用。

.PARAMETER ForceInstall
强制运行 npm ci 重新安装前端依赖。

.EXAMPLE
.\tools\build.ps1 .\release

.EXAMPLE
.\tools\build.ps1 .\release -p web

.EXAMPLE
.\tools\build.ps1 .\release -p server,client
#>
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [ValidateNotNullOrEmpty()]
    [string]$OutputPath,

    [Alias('p', 'components')]
    [ValidateSet('all', 'web', 'server', 'client')]
    [string[]]$Platform = @('all'),

    [switch]$ForceInstall
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$ProjectRoot = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
$WebDir = Join-Path $ProjectRoot 'web'
$ServerDir = Join-Path $ProjectRoot 'server'
$ClientDir = Join-Path $ProjectRoot 'client'
$OutputDirectory = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
$WebOutput = Join-Path $OutputDirectory 'web'

if ($OutputDirectory -eq [System.IO.Path]::GetPathRoot($OutputDirectory)) {
    throw '输出路径不能是文件系统根目录。'
}
if ($OutputDirectory -eq $ProjectRoot -or $OutputDirectory -eq $WebDir -or $OutputDirectory.StartsWith("$WebDir$([System.IO.Path]::DirectorySeparatorChar)", [System.StringComparison]::OrdinalIgnoreCase)) {
    throw '输出路径不能是项目根目录、web 目录或其子目录。'
}

$Selected = @($Platform | ForEach-Object { $_.ToLowerInvariant() } | Select-Object -Unique)
if ($Selected -contains 'all' -or $Selected.Count -eq 0) {
    $Selected = @('web', 'server', 'client')
}
$BuildWeb = $Selected -contains 'web'
$BuildServer = $Selected -contains 'server'
$BuildClient = $Selected -contains 'client'

$NpmCommand = if ($env:OS -eq 'Windows_NT') { 'npm.cmd' } else { 'npm' }
$RequiredCommands = @()
if ($BuildWeb) {
    $RequiredCommands += $NpmCommand
}
if ($BuildServer -or $BuildClient) {
    $RequiredCommands += 'go'
}
foreach ($Command in $RequiredCommands) {
    if (-not (Get-Command $Command -ErrorAction SilentlyContinue)) {
        throw "未找到构建依赖：$Command"
    }
}

New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null

if ($BuildWeb) {
    $PackageJson = Join-Path $WebDir 'package.json'
    $PackageLock = Join-Path $WebDir 'package-lock.json'
    $InstalledLock = Join-Path $WebDir 'node_modules\.package-lock.json'
    $NeedsInstall = $ForceInstall -or -not (Test-Path -LiteralPath $InstalledLock)
    if (-not $NeedsInstall) {
        $InstalledAt = (Get-Item -LiteralPath $InstalledLock).LastWriteTimeUtc
        $NeedsInstall = (Get-Item -LiteralPath $PackageJson).LastWriteTimeUtc -gt $InstalledAt -or
            (Get-Item -LiteralPath $PackageLock).LastWriteTimeUtc -gt $InstalledAt
    }

    if ($NeedsInstall) {
        Write-Host '==> 安装前端依赖'
        & $NpmCommand --prefix $WebDir ci
        if ($LASTEXITCODE -ne 0) {
            throw "前端依赖安装失败，退出码：$LASTEXITCODE"
        }
    }
    else {
        Write-Host '==> 前端依赖未变化，跳过安装'
    }

    Write-Host '==> 构建前端'
    & $NpmCommand --prefix $WebDir run build
    if ($LASTEXITCODE -ne 0) {
        throw "前端构建失败，退出码：$LASTEXITCODE"
    }

    if (Test-Path -LiteralPath $WebOutput) {
        Remove-Item -LiteralPath $WebOutput -Recurse -Force
    }
    Copy-Item -LiteralPath (Join-Path $WebDir 'dist') -Destination $WebOutput -Recurse
}

$BinaryName = if ($env:OS -eq 'Windows_NT') { 'mahoujin.exe' } else { 'mahoujin' }
$MahoujinPath = Join-Path $OutputDirectory $BinaryName
$ClientBinaryName = if ($env:OS -eq 'Windows_NT') { 'mahoujin-client.exe' } else { 'mahoujin-client' }
$ClientPath = Join-Path $OutputDirectory $ClientBinaryName

if ($BuildServer -or $BuildClient) {
    $PreviousCgoEnabled = $env:CGO_ENABLED
    try {
        $env:CGO_ENABLED = '0'
        if ($BuildServer) {
            Write-Host '==> 构建 Server'
            Push-Location $ServerDir
            try {
                & go build -trimpath -o $MahoujinPath ./cmd/server
                if ($LASTEXITCODE -ne 0) {
                    throw "Server 构建失败，退出码：$LASTEXITCODE"
                }
            }
            finally {
                Pop-Location
            }
        }
        if ($BuildClient) {
            Write-Host '==> 构建 mahoujin-client'
            Push-Location $ClientDir
            try {
                $UpdaterName = if ($env:OS -eq 'Windows_NT') { 'updater.exe' } else { 'updater' }
                & go build -trimpath -o (Join-Path $OutputDirectory $UpdaterName) ./cmd/updater
                if ($LASTEXITCODE -ne 0) { throw "updater 构建失败，退出码：$LASTEXITCODE" }
                & go build -trimpath -o $ClientPath ./cmd/mahoujin-client
                if ($LASTEXITCODE -ne 0) {
                    throw "mahoujin-client 构建失败，退出码：$LASTEXITCODE"
                }
            }
            finally {
                Pop-Location
            }
        }
    }
    finally {
        $env:CGO_ENABLED = $PreviousCgoEnabled
    }
}

Write-Host ''
Write-Host "构建完成：$OutputDirectory"
if ($BuildServer) {
    Write-Host "Mahoujin：$MahoujinPath"
}
if ($BuildClient) {
    Write-Host "Client：$ClientPath"
}
if ($BuildWeb) {
    Write-Host "前端目录：$WebOutput"
}
if ($BuildServer -or $BuildClient) {
    Write-Host '配置文件不再随构建生成，需要时运行：'
    if ($BuildServer) {
        Write-Host "  $MahoujinPath init-config --comfyui <目录>  # 局域网部署，启动后缓存约 25.9 GiB"
        Write-Host "  $MahoujinPath init-config <路径>           # 仅监控"
    }
    if ($BuildClient) {
        Write-Host "  $ClientPath init-config <路径>"
    }
    Write-Host '注意：mahoujin.toml / mahoujin-client.toml（实际配置）不会被修改'
}
