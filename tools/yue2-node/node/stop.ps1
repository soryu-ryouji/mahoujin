[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath($PSScriptRoot)
$runDirectory = Join-Path $root 'run'

function Stop-RecordedProcess {
    param([string]$Name)

    $recordPath = Join-Path $runDirectory ($Name + '.json')
    if (-not (Test-Path -LiteralPath $recordPath -PathType Leaf)) {
        Write-Host "$Name：没有本节点记录的进程"
        return
    }
    $record = Get-Content -LiteralPath $recordPath -Raw -Encoding UTF8 | ConvertFrom-Json
    $process = Get-Process -Id ([int]$record.processId) -ErrorAction SilentlyContinue
    if (-not $process) {
        Remove-Item -LiteralPath $recordPath -Force
        Write-Host "$Name：进程已经结束"
        return
    }

    $expected = [IO.Path]::GetFullPath([string]$record.executable)
    $actual = [IO.Path]::GetFullPath($process.Path)
    if (-not $actual.Equals($expected, [StringComparison]::OrdinalIgnoreCase)) {
        throw "拒绝停止 PID $($process.Id)：实际程序路径与本节点记录不一致"
    }

    Write-Host "停止 $Name（PID $($process.Id)）"
    Stop-Process -Id $process.Id
    Wait-Process -Id $process.Id -Timeout 15 -ErrorAction SilentlyContinue
    if (Get-Process -Id $process.Id -ErrorAction SilentlyContinue) {
        throw "$Name 未在 15 秒内退出"
    }
    Remove-Item -LiteralPath $recordPath -Force
}

# Stop heartbeat first, then the generation service. Only PIDs recorded by this
# package are eligible, and their executable paths must still match.
Stop-RecordedProcess -Name 'mahoujin-client'
Stop-RecordedProcess -Name 'yue-server'
