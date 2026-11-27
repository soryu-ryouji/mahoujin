[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$ServerUrl,

    [Parameter(Mandatory = $true)]
    [string]$NodeId,

    [string]$HostId,

    [string]$AdvertiseUrl,

    [ValidateRange(1, 65535)]
    [int]$YuePort = 18087,

    [string]$Pipeline = '',

    [switch]$Force
)

$ErrorActionPreference = 'Stop'
$namePattern = '^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$'
if ($NodeId -notmatch $namePattern) {
    throw 'NodeId 需为 1-64 位字母、数字、点、下划线或连字符'
}
if ([string]::IsNullOrWhiteSpace($HostId)) {
    $HostId = $NodeId
}
if ($HostId -notmatch $namePattern -or ($Pipeline -ne '' -and $Pipeline -notmatch $namePattern)) {
    throw 'HostId 或 Pipeline 格式无效'
}

$uri = $null
if (-not [Uri]::TryCreate($ServerUrl, [UriKind]::Absolute, [ref]$uri) -or $uri.Scheme -notin 'http', 'https') {
    throw 'ServerUrl 必须是有效的 HTTP(S) 地址'
}
$ServerUrl = $ServerUrl.TrimEnd('/')
if (-not [string]::IsNullOrWhiteSpace($AdvertiseUrl)) {
    $advertise = $null
    if (-not [Uri]::TryCreate($AdvertiseUrl, [UriKind]::Absolute, [ref]$advertise) -or $advertise.Scheme -notin 'http', 'https') {
        throw 'AdvertiseUrl 必须是有效的 HTTP(S) 地址'
    }
    $AdvertiseUrl = $AdvertiseUrl.TrimEnd('/')
}

$token = $env:MAHOUJIN_CLIENT_TOKEN
if ([string]::IsNullOrWhiteSpace($token)) {
    $secure = Read-Host '请输入 Mahoujin client token（输入不显示）' -AsSecureString
    $pointer = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($secure)
    try {
        $token = [Runtime.InteropServices.Marshal]::PtrToStringBSTR($pointer)
    }
    finally {
        [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($pointer)
    }
}
if ([string]::IsNullOrWhiteSpace($token) -or $token -match '[\r\n]') {
    throw 'client token 不能为空或包含换行'
}

function ConvertTo-TomlString {
    param([string]$Value)
    return '"' + $Value.Replace('\', '\\').Replace('"', '\"') + '"'
}

$configPath = Join-Path $PSScriptRoot 'mahoujin-client.toml'
if ((Test-Path -LiteralPath $configPath) -and -not $Force) {
    throw "配置已存在：$configPath；需要覆盖时显式添加 -Force"
}

$lines = @(
    '# 本文件包含节点 token，不要随公共离线包分发。',
    ('server_url = ' + (ConvertTo-TomlString $ServerUrl)),
    ('token = ' + (ConvertTo-TomlString $token)),
    ('client_id = ' + (ConvertTo-TomlString $NodeId)),
    ('host_id = ' + (ConvertTo-TomlString $HostId)),
    'listen = "0.0.0.0:9100"'
)
if (-not [string]::IsNullOrWhiteSpace($AdvertiseUrl)) {
    $lines += 'advertise_url = ' + (ConvertTo-TomlString $AdvertiseUrl)
}
$lines += @(
    '',
    '[[resources]]',
    'id = "yue2-main"',
    ('name = ' + (ConvertTo-TomlString ($NodeId + ' / YuE2'))),
    'provider = "yue2"',
    ('base_url = "http://127.0.0.1:' + $YuePort + '"'),
    'enabled = true'
)
if ($Pipeline -ne '') {
    $lines += ('pipelines = ["' + $Pipeline + '"]')
}
else {
    $lines += 'auto_pipelines = true'
}
$lines += ''
$encoding = New-Object Text.UTF8Encoding($false)
[IO.File]::WriteAllText($configPath, ($lines -join [Environment]::NewLine), $encoding)
Write-Host "已写入 $configPath"
Write-Host "节点：$NodeId；YuE2：http://127.0.0.1:$YuePort；agent：0.0.0.0:9100"
if ($Pipeline -ne '') {
    Write-Host "手动管线：$Pipeline"
}
else {
    Write-Host '管线：Server 首次心跳时自动创建 yue2-song'
}
Write-Host 'token 没有显示在终端中。接下来运行 .\start.ps1。'
