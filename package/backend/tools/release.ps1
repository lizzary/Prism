param(
    [string]$Version = (Get-Content (Join-Path $PSScriptRoot '../VERSION') -Raw).Trim(),
    [switch]$CUDA,
    [string]$VCRuntime = $env:VCToolsRedistDir
)
$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^[a-zA-Z0-9._+-]+$') { throw 'Invalid version string' }
if ((go env GOOS) -ne 'windows' -or (go env GOARCH) -ne 'amd64') { throw 'Set up a Windows x64 Go toolchain.' }
if (!$VCRuntime) { throw 'Pass -VCRuntime with the x64 Microsoft.VC*.CRT directory or set VCToolsRedistDir.' }
$crt = Get-Item -LiteralPath $VCRuntime
if (!(Test-Path -LiteralPath (Join-Path $crt.FullName 'vcruntime140.dll'))) {
    $crt = Get-ChildItem -Path (Join-Path $crt.FullName 'x64/Microsoft.VC*.CRT') -Directory | Select-Object -First 1
}
if (!$crt -or !(Test-Path -LiteralPath (Join-Path $crt.FullName 'msvcp140.dll'))) { throw 'Missing Visual C++ x64 redistributable CRT files.' }
$backend = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$bin = Join-Path $backend 'bin'
[IO.Directory]::CreateDirectory($bin) | Out-Null
$stage = Join-Path $bin ('release-' + [guid]::NewGuid().ToString('N'))
$suffix = if ($CUDA) { '-cuda' } else { '' }
$zip = Join-Path $bin "Prism-$Version-windows-x64$suffix.zip"
[IO.Directory]::CreateDirectory($stage) | Out-Null
try {
    & (Join-Path $PSScriptRoot 'prepare-dependence.ps1') -CUDA:$CUDA -Destination (Join-Path $stage 'dependence')
    Copy-Item (Join-Path $crt.FullName '*.dll') -Destination $stage
    & (Join-Path $PSScriptRoot 'build.ps1') -Version $Version -Output (Join-Path $stage 'prism.exe')
    Push-Location (Join-Path $backend '../frontend')
    try {
        if (!(Test-Path 'node_modules/.bin/vite.cmd')) {
            npm.cmd ci
            if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
        }
        npm.cmd run build
        if ($LASTEXITCODE -ne 0) { throw 'Frontend build failed' }
        Copy-Item -Recurse -LiteralPath 'dist' -Destination (Join-Path $stage 'frontend')
    } finally { Pop-Location }
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'RELEASE.txt') -Destination $stage
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::CreateFromDirectory($stage, "$stage.zip")
    Move-Item -Force -LiteralPath "$stage.zip" -Destination $zip
    Write-Output $zip
} finally {
    if ((Split-Path -Parent ([IO.Path]::GetFullPath($stage))) -eq $bin -and (Split-Path -Leaf $stage) -match '^release-[0-9a-f]{32}$') {
        Remove-Item -Recurse -Force -LiteralPath $stage
        if (Test-Path -LiteralPath "$stage.zip") { Remove-Item -LiteralPath "$stage.zip" }
    }
}
