[CmdletBinding()]
param([switch]$Quick)

$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath($PSScriptRoot)
$manifestPath = Join-Path $root 'manifest.json'
if (-not (Test-Path -LiteralPath $manifestPath -PathType Leaf)) {
    throw "找不到 manifest.json：$manifestPath"
}
$manifest = Get-Content -LiteralPath $manifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
$count = 0
$total = [long]0
foreach ($entry in $manifest.files) {
    $relative = ([string]$entry.path).Replace('/', '\')
    $path = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($root + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) {
        throw "清单包含越界路径：$relative"
    }
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) {
        throw "缺少文件：$relative"
    }
    $file = Get-Item -LiteralPath $path
    if ($file.Length -ne [long]$entry.bytes) {
        throw "文件大小不匹配：$relative"
    }
    if (-not $Quick) {
        $actual = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -ne $entry.sha256) {
            throw "SHA-256 不匹配：$relative"
        }
    }
    $count++
    $total += $file.Length
}
Write-Host ("校验通过：{0} 个文件，{1:N2} GiB；模式：{2}" -f $count, ($total / 1GB), $(if ($Quick) { '大小检查' } else { 'SHA-256' }))
