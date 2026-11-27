[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$StudioRoot,

    [string]$OutputDirectory,

    # 已下载模型的缓存目录；缺省时只用 Studio 的 data\models\yue2-cpp，再下载。
    [string]$ModelDirectory,

    # 包含 cublas64_13.dll、cublasLt64_13.dll、cudart64_13.dll 的目录。
    # Studio 本身不带这些 DLL；缺省时尝试 CUDA_PATH 与已安装的 CUDA 13 Toolkit。
    [string]$CudaRuntimeDirectory,

    # Hugging Face 镜像根地址，例如 https://hf-mirror.com；只影响缺失模型的下载。
    [string]$HuggingFaceMirror,

    [switch]$NoZip
)

$ErrorActionPreference = 'Stop'

function Resolve-AbsolutePath {
    param([Parameter(Mandatory = $true)][string]$Path)
    if ([IO.Path]::IsPathRooted($Path)) {
        return [IO.Path]::GetFullPath($Path)
    }
    return [IO.Path]::GetFullPath((Join-Path (Get-Location).Path $Path))
}

function Write-Utf8File {
    param([string]$Path, [string]$Content)
    $encoding = New-Object Text.UTF8Encoding($false)
    [IO.File]::WriteAllText($Path, $Content, $encoding)
}

function Assert-Model {
    param([string]$Path, $Definition)

    $file = Get-Item -LiteralPath $Path
    if ($file.Length -ne [long]$Definition.bytes) {
        throw "模型 $($Definition.name) 大小不匹配：实际 $($file.Length)，应为 $($Definition.bytes)"
    }
    $actual = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actual -ne $Definition.sha256) {
        throw "模型 $($Definition.name) SHA-256 不匹配：$actual"
    }
    return $actual
}

function Receive-Model {
    param([string]$Url, [string]$Destination)

    $curl = Get-Command curl.exe -ErrorAction SilentlyContinue
    if (-not $curl) {
        throw '下载缺失模型需要 Windows 自带的 curl.exe'
    }
    $partial = $Destination + '.part'
    Write-Host "下载 $(Split-Path -Leaf $Destination)"
    & $curl.Source --fail --location --retry 5 --retry-delay 10 --retry-all-errors --continue-at - --output $partial $Url
    if ($LASTEXITCODE -ne 0) {
        throw "模型下载失败：$Url；已保留 $partial，可重新运行继续下载"
    }
    Move-Item -LiteralPath $partial -Destination $Destination
}

function Resolve-CudaRuntime {
    param([string]$Hint)

    $names = @('cublas64_13.dll', 'cublasLt64_13.dll', 'cudart64_13.dll')
    $candidates = @()
    if (-not [string]::IsNullOrWhiteSpace($Hint)) {
        $candidates += (Resolve-AbsolutePath $Hint)
    }
    if (-not [string]::IsNullOrWhiteSpace($env:CUDA_PATH)) {
        $candidates += (Join-Path $env:CUDA_PATH 'bin')
    }
    $toolkitRoot = 'C:\Program Files\NVIDIA GPU Computing Toolkit\CUDA'
    if (Test-Path -LiteralPath $toolkitRoot) {
        Get-ChildItem -LiteralPath $toolkitRoot -Directory |
            Sort-Object Name -Descending |
            ForEach-Object { $candidates += (Join-Path $_.FullName 'bin') }
    }
    foreach ($candidate in $candidates) {
        if (-not (Test-Path -LiteralPath $candidate -PathType Container)) {
            continue
        }
        $missing = @($names | Where-Object { -not (Test-Path -LiteralPath (Join-Path $candidate $_) -PathType Leaf) })
        if ($missing.Count -eq 0) {
            return $candidate
        }
    }
    throw "缺少 CUDA 13 运行库（$($names -join '、')）。请用 -CudaRuntimeDirectory 指定包含这些 DLL 的目录（例如 ComfyUI 的 python_embeded\Lib\site-packages\torch\lib），或安装 CUDA 13 Toolkit。"
}

function ConvertTo-MirrorUrl {
    param([string]$Url, [string]$Mirror)

    if ([string]::IsNullOrWhiteSpace($Mirror)) {
        return $Url
    }
    $trimmed = $Mirror.TrimEnd('/')
    if ($Url -notmatch '^https://huggingface\.co/(.+)$') {
        return $Url
    }
    return $trimmed + '/' + $Matches[1]
}

if (-not [Environment]::Is64BitOperatingSystem -or $env:OS -ne 'Windows_NT') {
    throw '此打包脚本只生成 Windows x64 节点包'
}

$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$studio = Resolve-AbsolutePath $StudioRoot
if ([string]::IsNullOrWhiteSpace($OutputDirectory)) {
    $OutputDirectory = Join-Path $repoRoot 'release\yue2-node-windows-x64-cuda13-full'
}
$output = Resolve-AbsolutePath $OutputDirectory
$zipPath = $output + '.zip'

if (Test-Path -LiteralPath $output) {
    throw "输出目录已存在，为避免混入旧文件已停止：$output"
}
if (-not $NoZip -and (Test-Path -LiteralPath $zipPath)) {
    throw "ZIP 已存在：$zipPath"
}
if ($output -eq $studio -or $output.StartsWith($studio + [IO.Path]::DirectorySeparatorChar, [StringComparison]::OrdinalIgnoreCase)) {
    throw '输出目录不能位于 YuE2 Studio 安装目录内'
}

$assetPath = Join-Path $PSScriptRoot 'models.json'
$assets = Get-Content -LiteralPath $assetPath -Raw -Encoding UTF8 | ConvertFrom-Json
$runtimeSource = Join-Path $studio 'resources\yue2-cpp'
$modelSource = Join-Path $studio 'data\models\yue2-cpp'
$runtimeStampPath = Join-Path $runtimeSource 'runtime.json'
$serverPath = Join-Path $runtimeSource 'yue-server.exe'
if (-not (Test-Path -LiteralPath $serverPath -PathType Leaf)) {
    throw "找不到 yue-server：$serverPath；请用 -StudioRoot 指定 YuE2 Studio 根目录"
}

$runtimeStamp = Get-Content -LiteralPath $runtimeStampPath -Raw -Encoding UTF8 | ConvertFrom-Json
if ($runtimeStamp.commit -ne $assets.engine.commit) {
    throw "Studio 引擎版本 $($runtimeStamp.commit) 与本工具固定版本 $($assets.engine.commit) 不同，请先更新 models.json 并重新验证"
}

Write-Host "创建节点目录：$output"
New-Item -ItemType Directory -Path $output -Force | Out-Null

# Target-machine scripts and documentation never contain deployment secrets.
$nodeTemplate = Join-Path $PSScriptRoot 'node'
Copy-Item -Path (Join-Path $nodeTemplate '*') -Destination $output -Recurse
Copy-Item -Path (Join-Path $PSScriptRoot 'licenses') -Destination $output -Recurse

Write-Host '复制 CUDA 13 运行库'
$runtimeDestination = Join-Path $output 'runtime'
New-Item -ItemType Directory -Path $runtimeDestination -Force | Out-Null
$runtimeFiles = Get-ChildItem -LiteralPath $runtimeSource -Recurse -File
foreach ($file in $runtimeFiles) {
    $relative = $file.FullName.Substring($runtimeSource.Length).TrimStart('\', '/')
    if ($relative -match '^cuda12[\\/]' -or $file.Name -eq 'cudart64_12.dll') {
        continue
    }
    if ($file.Extension -notin '.exe', '.dll') {
        continue
    }
    $destination = Join-Path $runtimeDestination $relative
    $parent = Split-Path -Parent $destination
    New-Item -ItemType Directory -Path $parent -Force | Out-Null
    Copy-Item -LiteralPath $file.FullName -Destination $destination
}

# Studio 的 resources\yue2-cpp 不含 cuBLAS/cudart；目标机也不要求安装 CUDA Toolkit。
$cudaNames = @('cublas64_13.dll', 'cublasLt64_13.dll', 'cudart64_13.dll')
$cudaMissing = @($cudaNames | Where-Object { -not (Test-Path -LiteralPath (Join-Path $runtimeDestination $_) -PathType Leaf) })
if ($cudaMissing.Count -gt 0) {
    $cudaSource = Resolve-CudaRuntime -Hint $CudaRuntimeDirectory
    Write-Host "复制 CUDA 13 运行库：$cudaSource"
    foreach ($name in $cudaNames) {
        Copy-Item -LiteralPath (Join-Path $cudaSource $name) -Destination (Join-Path $runtimeDestination $name) -Force
    }
}

$requiredRuntime = @(
    'yue-server.exe',
    'ggml.dll',
    'ggml-base.dll',
    'ggml-cpu-x64.dll',
    'cuda13\ggml-cuda.dll',
    'cublas64_13.dll',
    'cublasLt64_13.dll',
    'cudart64_13.dll',
    'msvcp140.dll',
    'vcruntime140.dll',
    'vcomp140.dll'
)
foreach ($relative in $requiredRuntime) {
    if (-not (Test-Path -LiteralPath (Join-Path $runtimeDestination $relative) -PathType Leaf)) {
        throw "运行库不完整，缺少：$relative"
    }
}

$modelDestination = Join-Path $output 'models'
New-Item -ItemType Directory -Path $modelDestination -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $output 'adapters') -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $output 'logs') -Force | Out-Null

$modelHashes = @{}
$modelSources = @()
if (-not [string]::IsNullOrWhiteSpace($ModelDirectory)) {
    $modelSources += (Resolve-AbsolutePath $ModelDirectory)
}
$modelSources += $modelSource
foreach ($definition in $assets.models) {
    $source = $null
    foreach ($directory in $modelSources) {
        $candidate = Join-Path $directory $definition.name
        if (Test-Path -LiteralPath $candidate -PathType Leaf) {
            $source = $candidate
            break
        }
    }
    $destination = Join-Path $modelDestination $definition.name
    if ($source) {
        Write-Host "复用本机模型：$($definition.name)"
        Copy-Item -LiteralPath $source -Destination $destination
    }
    else {
        Write-Host "本机没有 $($definition.name)，将从固定来源下载"
        $url = ConvertTo-MirrorUrl -Url $definition.url -Mirror $HuggingFaceMirror
        Receive-Model -Url $url -Destination $destination
    }
    $modelHashes[$definition.name] = Assert-Model -Path $destination -Definition $definition
}

Write-Host '构建 mahoujin-client.exe'
$go = Get-Command go.exe -ErrorAction SilentlyContinue
if (-not $go) {
    $go = Get-Command go -ErrorAction SilentlyContinue
}
if (-not $go) {
    throw '制作节点包需要 Go；只有制作机需要安装，目标节点不需要'
}
$clientDirectory = Join-Path $repoRoot 'client'
$clientOutput = Join-Path $output 'mahoujin-client.exe'
Push-Location $clientDirectory
try {
    & $go.Source build -trimpath -o $clientOutput .\cmd\mahoujin-client
    if ($LASTEXITCODE -ne 0) {
        throw 'mahoujin-client 构建失败'
    }
}
finally {
    Pop-Location
}

Write-Host '生成完整文件校验清单'
$manifestFiles = @()
$allFiles = Get-ChildItem -LiteralPath $output -Recurse -File | Sort-Object FullName
foreach ($file in $allFiles) {
    $relative = $file.FullName.Substring($output.Length).TrimStart('\', '/').Replace('\', '/')
    $hash = if ($relative.StartsWith('models/') -and $modelHashes.ContainsKey($file.Name)) {
        $modelHashes[$file.Name]
    }
    else {
        (Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
    }
    $manifestFiles += [ordered]@{
        path = $relative
        bytes = [long]$file.Length
        sha256 = $hash
    }
}

$manifest = [ordered]@{
    schema = 1
    createdAt = [DateTimeOffset]::UtcNow.ToString('o')
    engine = $assets.engine
    device = 'CUDA0'
    models = $assets.models
    files = $manifestFiles
}
Write-Utf8File -Path (Join-Path $output 'manifest.json') -Content ($manifest | ConvertTo-Json -Depth 8)

$packageBytes = [long](($allFiles | Measure-Object -Property Length -Sum).Sum)
if (-not $NoZip) {
    Write-Host "压缩完整离线包：$zipPath"
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::CreateFromDirectory($output, $zipPath, [IO.Compression.CompressionLevel]::Optimal, $false)
    $zipHash = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
    Write-Utf8File -Path ($zipPath + '.sha256') -Content ($zipHash + '  ' + (Split-Path -Leaf $zipPath) + [Environment]::NewLine)
}

Write-Host ''
Write-Host '节点包制作完成。'
Write-Host "目录：$output"
if (-not $NoZip) {
    $zip = Get-Item -LiteralPath $zipPath
    Write-Host ("ZIP：{0}（{1:N2} GiB）" -f $zip.FullName, ($zip.Length / 1GB))
    Write-Host "ZIP SHA-256：$zipPath.sha256"
}
Write-Host ("文件内容合计：{0:N2} GiB；模型 {1} 个" -f ($packageBytes / 1GB), $assets.models.Count)
Write-Host '目标机先阅读包内 README.md，再运行 configure.ps1 和 start.ps1。'
