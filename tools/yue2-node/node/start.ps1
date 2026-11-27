[CmdletBinding()]
param(
    [string]$Device = 'CUDA0',

    [ValidateRange(1, 65535)]
    [int]$Port = 18087,

    [switch]$ServerOnly
)

$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath($PSScriptRoot)
$runtime = Join-Path $root 'runtime'
$server = Join-Path $runtime 'yue-server.exe'
$client = Join-Path $root 'mahoujin-client.exe'
$config = Join-Path $root 'mahoujin-client.toml'
$logs = Join-Path $root 'logs'
$run = Join-Path $root 'run'
New-Item -ItemType Directory -Path $logs, $run -Force | Out-Null

if (-not $ServerOnly -and -not (Test-Path -LiteralPath $config -PathType Leaf)) {
    throw "缺少 $config；请先运行 .\configure.ps1"
}
$required = @(
    $server,
    (Join-Path $runtime 'cuda13\ggml-cuda.dll'),
    (Join-Path $runtime 'cublas64_13.dll'),
    (Join-Path $runtime 'cublasLt64_13.dll'),
    (Join-Path $root 'models\YuE2-3B-Q6_K.gguf'),
    (Join-Path $root 'models\YuE2-Vae-F32.gguf'),
    (Join-Path $root 'models\nar_lora_joint_v9.safetensors'),
    (Join-Path $root 'models\SheetSage2-Q8_0.gguf'),
    (Join-Path $root 'models\MERT-v2-FullSong-Q8_0.gguf')
)
if (-not $ServerOnly) {
    $required += $client
}
foreach ($path in $required) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        throw "节点包不完整，缺少：$path；请先运行 .\verify.ps1"
    }
}

function Test-YueHealth {
    try {
        $response = Invoke-RestMethod -Uri ("http://127.0.0.1:{0}/health" -f $Port) -TimeoutSec 2
        return $response.status -eq 'ok'
    }
    catch {
        return $false
    }
}

function Test-RecordedProcess {
    param([string]$Name)

    $recordPath = Join-Path $run ($Name + '.json')
    if (-not (Test-Path -LiteralPath $recordPath -PathType Leaf)) {
        return $false
    }
    try {
        $record = Get-Content -LiteralPath $recordPath -Raw -Encoding UTF8 | ConvertFrom-Json
        $process = Get-Process -Id ([int]$record.processId) -ErrorAction SilentlyContinue
        if (-not $process) {
            return $false
        }
        return [IO.Path]::GetFullPath($process.Path).Equals([IO.Path]::GetFullPath([string]$record.executable), [StringComparison]::OrdinalIgnoreCase)
    }
    catch {
        return $false
    }
}

function Save-ProcessRecord {
    param([string]$Name, $Process, [string]$Executable)

    $record = [ordered]@{
        processId = $Process.Id
        executable = [IO.Path]::GetFullPath($Executable)
        startedAt = [DateTimeOffset]::UtcNow.ToString('o')
    }
    $path = Join-Path $run ($Name + '.json')
    $encoding = New-Object Text.UTF8Encoding($false)
    [IO.File]::WriteAllText($path, ($record | ConvertTo-Json), $encoding)
}

function Start-LoggedProcess {
    param([string]$Name, [string]$Executable, [string[]]$Arguments)

    $stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
    $stdout = Join-Path $logs ($Name + '-' + $stamp + '.out.log')
    $stderr = Join-Path $logs ($Name + '-' + $stamp + '.err.log')
    $process = Start-Process -FilePath $Executable -WorkingDirectory $root -WindowStyle Hidden -ArgumentList $Arguments -RedirectStandardOutput $stdout -RedirectStandardError $stderr -PassThru
    return @($process, $stdout, $stderr)
}

if (Test-YueHealth) {
    Write-Host "YuE2 已在端口 $Port 提供服务，跳过重复启动"
}
elseif (Test-RecordedProcess -Name 'yue-server') {
    Write-Host '本节点启动的 YuE2 正在初始化'
}
else {
    $listener = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue
    if ($listener) {
        throw "端口 $Port 已被其他程序占用"
    }

    $arguments = @(
        '--model', ('"{0}"' -f (Join-Path $root 'models\YuE2-3B-Q6_K.gguf')),
        '--vae', ('"{0}"' -f (Join-Path $root 'models\YuE2-Vae-F32.gguf')),
        '--companion', ('"{0}"' -f (Join-Path $root 'models\nar_lora_joint_v9.safetensors')),
        '--transcriber', ('"{0}"' -f (Join-Path $root 'models\SheetSage2-Q8_0.gguf')),
        '--adapters', ('"{0}"' -f (Join-Path $root 'adapters')),
        '--host', '127.0.0.1',
        '--port', ([string]$Port),
        '--max-batch', '1',
        '--nar-halo', '750',
        '--device', $Device
    )

    # This runtime contains CUDA 13. Its backend is loaded explicitly because
    # ggml-cuda.dll lives in cuda13/ rather than beside yue-server.exe.
    $oldBackend = $env:YUE_CUDA_BACKEND
    $oldPath = $env:PATH
    try {
        $env:YUE_CUDA_BACKEND = Join-Path $runtime 'cuda13\ggml-cuda.dll'
        $env:PATH = $runtime + [IO.Path]::PathSeparator + $oldPath
        $started = Start-LoggedProcess -Name 'yue-server' -Executable $server -Arguments $arguments
    }
    finally {
        $env:PATH = $oldPath
        if ($null -eq $oldBackend) {
            Remove-Item Env:YUE_CUDA_BACKEND -ErrorAction SilentlyContinue
        }
        else {
            $env:YUE_CUDA_BACKEND = $oldBackend
        }
    }
    $serverProcess = $started[0]
    Save-ProcessRecord -Name 'yue-server' -Process $serverProcess -Executable $server
    Write-Host "YuE2 已启动，PID $($serverProcess.Id)"
}

$deadline = [DateTime]::UtcNow.AddSeconds(30)
while (-not (Test-YueHealth)) {
    if ([DateTime]::UtcNow -ge $deadline) {
        throw "YuE2 健康检查超时；请查看 $logs 中最新的 yue-server 日志"
    }
    Start-Sleep -Milliseconds 500
}
Write-Host "YuE2 健康：http://127.0.0.1:$Port/health"

if ($ServerOnly) {
    return
}

if (Test-RecordedProcess -Name 'mahoujin-client') {
    Write-Host 'mahoujin-client 已在运行，跳过重复启动'
    return
}
$existingClient = Get-Process -Name 'mahoujin-client' -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and [IO.Path]::GetFullPath($_.Path).Equals($client, [StringComparison]::OrdinalIgnoreCase)
} | Select-Object -First 1
if ($existingClient) {
    Write-Host "mahoujin-client 已由此节点目录启动，PID $($existingClient.Id)"
    return
}

$startedClient = Start-LoggedProcess -Name 'mahoujin-client' -Executable $client -Arguments @('--config', ('"{0}"' -f $config))
$clientProcess = $startedClient[0]
Start-Sleep -Seconds 2
if ($clientProcess.HasExited) {
    throw "mahoujin-client 启动失败；请查看 $($startedClient[2])"
}
Save-ProcessRecord -Name 'mahoujin-client' -Process $clientProcess -Executable $client
Write-Host "mahoujin-client 已启动，PID $($clientProcess.Id)"
Write-Host '请确认该节点已出现在 Mahoujin 控制台；跨机器时放行 agent TCP 9100。'
