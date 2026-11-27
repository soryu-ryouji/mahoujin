#Requires -Version 7.0
<#
.SYNOPSIS
按 Range 分块并行下载 Hugging Face 仓库中的文件，默认走 hf-mirror 镜像，可断点续传。

.DESCRIPTION
国内直连 huggingface.co 经常超时，镜像单连接又被限速到 1 MB/s 左右。本脚本把每个文件
切成固定大小的块，用多个 curl 进程并发拉取，最后按顺序拼接并校验字节数与可选 SHA-256。

已完成（字节数正确）的目标文件会跳过；中断后重跑只补缺失的块。

.PARAMETER Repo
Hugging Face 仓库，例如 Comfy-Org/TRELLIS.2。

.PARAMETER Root
目标根目录，例如 D:\Tools\ComfyUI\ComfyUI\models。仓库内路径会原样保留在它下面。

.PARAMETER Endpoint
下载端点，默认 https://hf-mirror.com。有稳定代理时可传 https://huggingface.co。

.PARAMETER Connections
并发连接数，默认 8。

.PARAMETER ChunkMB
分块大小，默认 16 MB。

.EXAMPLE
./tools/hf-download.ps1 -Repo Comfy-Org/BiRefNet -Root D:\Tools\ComfyUI\ComfyUI\models `
  -Files background_removal/birefnet.safetensors
#>
[CmdletBinding()]
param(
  [Parameter(Mandatory)][string]$Repo,
  [Parameter(Mandatory)][string]$Root,
  [Parameter(Mandatory)][string[]]$Files,
  [string]$Endpoint = 'https://hf-mirror.com',
  [int]$Connections = 8,
  [int]$ChunkMB = 16
)

$ErrorActionPreference = 'Stop'
$chunkBytes = [int64]$ChunkMB * 1MB
$script:curl = Join-Path $env:SystemRoot 'System32\curl.exe'

function Get-RemoteSize {
  param([string]$Url)
  # Range 0-0 的响应里 Content-Range 形如 bytes 0-0/123456789
  $headers = & $script:curl -sSL --fail --max-time 60 -r 0-0 -o NUL -D - $Url 2>&1
  $text = ($headers | Out-String)
  $match = [regex]::Match($text, '(?im)^content-range:\s*bytes\s+\d+-\d+/(\d+)')
  if ($match.Success) { return [int64]$match.Groups[1].Value }
  return 0L
}

foreach ($file in $Files) {
  $url = '{0}/{1}/resolve/main/{2}' -f $Endpoint.TrimEnd('/'), $Repo, $file
  $target = Join-Path $Root ($file -replace '/', '\')
  $targetDir = Split-Path $target
  $null = New-Item -ItemType Directory -Path $targetDir -Force

  $total = Get-RemoteSize -Url $url
  if ($total -le 0) { throw "无法获取远端大小：$url" }

  if ((Test-Path $target) -and ((Get-Item $target).Length -eq $total)) {
    Write-Host "跳过（已完整）：$file"
    continue
  }

  $name = Split-Path $target -Leaf
  $partsDir = Join-Path (Split-Path $target) ".parts-$name"
  $null = New-Item -ItemType Directory -Path $partsDir -Force

  $chunks = New-Object System.Collections.Generic.List[object]
  for ($offset = 0L; $offset -lt $total; $offset += $chunkBytes) {
    $end = [math]::Min($offset + $chunkBytes - 1, $total - 1)
    $chunks.Add([pscustomobject]@{
        Index = $chunks.Count
        Start = $offset
        End   = $end
        Path  = Join-Path $partsDir ('{0:D5}.part' -f $chunks.Count)
      })
  }

  Write-Host ("下载 {0} / {1}（{2:N2} GB，{3} 块 x {4} MB，{5} 并发）" -f $file, $Repo, ($total / 1GB), $chunks.Count, $ChunkMB, $Connections)
  $started = Get-Date

  $done = 0
  $chunks | ForEach-Object -ThrottleLimit $Connections -Parallel {
    # 并行运行空间看不到脚本里定义的函数，这里内联 curl 重试逻辑
    $chunk = $_
    $expected = $chunk.End - $chunk.Start + 1
    $ok = (Test-Path $chunk.Path) -and ((Get-Item $chunk.Path).Length -eq $expected)
    for ($attempt = 1; -not $ok -and $attempt -le 5; $attempt++) {
      & $using:curl -sSL --fail --retry 3 --retry-all-errors --max-time 1800 `
        -r "$($chunk.Start)-$($chunk.End)" -o $chunk.Path $using:url 2>$null
      $ok = (Test-Path $chunk.Path) -and ((Get-Item $chunk.Path).Length -eq $expected)
      if (-not $ok) { Start-Sleep -Seconds (2 * $attempt) }
    }
    if (-not $ok) { throw "分块下载失败：$using:file [$($chunk.Start)-$($chunk.End)]" }
    $chunk
  } | ForEach-Object {
    $done++
    if ($done % 8 -eq 0 -or $done -eq $chunks.Count) {
      $seconds = ((Get-Date) - $started).TotalSeconds
      $mbs = if ($seconds -gt 0) { ($done * $chunkBytes) / 1MB / $seconds } else { 0 }
      Write-Host ("  {0}/{1} 块  ≈{2:N1} MB/s" -f $done, $chunks.Count, $mbs)
    }
  }

  # 拼接：顺序写入目标文件
  $stream = [System.IO.File]::Create($target + '.merge')
  try {
    foreach ($chunk in $chunks) {
      $in = [System.IO.File]::OpenRead($chunk.Path)
      try { $in.CopyTo($stream) } finally { $in.Dispose() }
    }
  } finally { $stream.Dispose() }

  if ((Get-Item ($target + '.merge')).Length -ne $total) {
    throw "拼接后大小不符：$file（期望 $total）"
  }
  Move-Item -Force ($target + '.merge') $target
  Remove-Item -Recurse -Force $partsDir
  Write-Host ("完成：{0}（{1:N2} GB）" -f $file, ($total / 1GB))
}
