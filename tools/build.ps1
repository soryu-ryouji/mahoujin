[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [ValidateNotNullOrEmpty()]
    [string]$OutputPath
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

$NpmCommand = if ($env:OS -eq 'Windows_NT') { 'npm.cmd' } else { 'npm' }
foreach ($Command in @($NpmCommand, 'go')) {
    if (-not (Get-Command $Command -ErrorAction SilentlyContinue)) {
        throw "未找到构建依赖：$Command"
    }
}

Write-Host '==> 安装前端依赖'
& $NpmCommand --prefix $WebDir ci
if ($LASTEXITCODE -ne 0) {
    throw "前端依赖安装失败，退出码：$LASTEXITCODE"
}

Write-Host '==> 构建前端'
& $NpmCommand --prefix $WebDir run build
if ($LASTEXITCODE -ne 0) {
    throw "前端构建失败，退出码：$LASTEXITCODE"
}

New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null
if (Test-Path -LiteralPath $WebOutput) {
    Remove-Item -LiteralPath $WebOutput -Recurse -Force
}
Copy-Item -LiteralPath (Join-Path $WebDir 'dist') -Destination $WebOutput -Recurse

$BinaryName = if ($env:OS -eq 'Windows_NT') { 'mahoujin.exe' } else { 'mahoujin' }
$MahoujinPath = Join-Path $OutputDirectory $BinaryName
$ClientBinaryName = if ($env:OS -eq 'Windows_NT') { 'mahoujin-client.exe' } else { 'mahoujin-client' }
$ClientPath = Join-Path $OutputDirectory $ClientBinaryName
$PreviousCgoEnabled = $env:CGO_ENABLED
try {
    $env:CGO_ENABLED = '0'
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
    Write-Host '==> 构建 mahoujin-client'
    Push-Location $ClientDir
    try {
        & go build -trimpath -o $ClientPath ./cmd/mahoujin-client
        if ($LASTEXITCODE -ne 0) {
            throw "mahoujin-client 构建失败，退出码：$LASTEXITCODE"
        }
    }
    finally {
        Pop-Location
    }
}
finally {
    $env:CGO_ENABLED = $PreviousCgoEnabled
}

Write-Host ''
Write-Host "构建完成：$OutputDirectory"
Write-Host "Mahoujin：$MahoujinPath"
Write-Host "Client：$ClientPath"
Write-Host "前端目录：$WebOutput"
Write-Host '配置文件不再随构建生成，需要时运行：'
Write-Host "  $MahoujinPath init-config <路径>"
Write-Host "  $ClientPath init-config <路径>"
Write-Host "注意：mahoujin.toml / mahoujin-client.toml（实际配置）不会被修改"
