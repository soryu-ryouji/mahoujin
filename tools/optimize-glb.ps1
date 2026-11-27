#Requires -Version 7.0
<#
.SYNOPSIS
把 ComfyUI 生成的 GLB 压到小游戏能用的体积。

.DESCRIPTION
gltf.transform 会做四件事：合并重复资源、量化顶点、压缩纹理、压缩几何。
三个预设对应不同的包体预算：

  balanced  1024 纹理 + meshopt，约 0.8 MB/模型，适合主要角色或道具
  small     512 纹理 + meshopt，约 0.4 MB/模型，适合场景小物件
  tiny      512 纹理 + Draco，约 0.35 MB/模型，需要运行时带 Draco 解码器

注意：meshopt 和 Draco 都是扩展压缩，导出后要用支持对应解码器的引擎
（three.js 需要 MeshoptDecoder / DRACOLoader，Unity 需要 glTFast 插件，
Godot 4 原生支持 meshopt 但不支持 Draco）。不接受扩展的引擎请用
-NoCompress，只压纹理。

.EXAMPLE
./tools/optimize-glb.ps1 -Path output/game-axe.glb -Preset small
#>
[CmdletBinding()]
param(
  [Parameter(Mandatory)][string]$Path,
  [string]$Output,
  [ValidateSet('balanced', 'small', 'tiny', 'texture-only')][string]$Preset = 'balanced',
  [switch]$Force
)

$ErrorActionPreference = 'Stop'
$source = (Resolve-Path -LiteralPath $Path).Path
if (-not $Output) {
  $directory = Split-Path $source
  $name = [System.IO.Path]::GetFileNameWithoutExtension($source)
  $Output = Join-Path $directory ("{0}.{1}.glb" -f $name, $Preset)
}
if ((Test-Path -LiteralPath $Output) -and -not $Force) {
  throw "目标已存在：$Output（确认覆盖加 -Force）"
}

$arguments = @{
  balanced       = @('--compress', 'meshopt', '--texture-compress', 'webp', '--texture-size', '1024')
  small          = @('--compress', 'meshopt', '--texture-compress', 'webp', '--texture-size', '512')
  tiny           = @('--compress', 'draco', '--texture-compress', 'webp', '--texture-size', '512')
  'texture-only' = @('--texture-compress', 'webp', '--texture-size', '512')
}[[string]$Preset]

Write-Host ("优化 {0} -> {1}（{2}）" -f (Split-Path $source -Leaf), (Split-Path $Output -Leaf), $Preset)
& npx --yes '@gltf-transform/cli@4.5.1' optimize $source $Output @arguments
if ($LASTEXITCODE -ne 0) { throw "gltf-transform 失败（exit $LASTEXITCODE）" }

$before = (Get-Item $source).Length
$after = (Get-Item $Output).Length
Write-Host ("完成：{0:N2} MB -> {1:N2} MB（缩小 {2:N1} 倍）" -f ($before / 1MB), ($after / 1MB), ($before / $after))
Write-Host "提示：meshopt / Draco 需要引擎侧解码器；导出给不支持扩展的引擎时用 -Preset texture-only。"
