param(
    [Parameter(Mandatory)][string]$Destination,
    [switch]$CUDA,
    [string]$Cache = (Join-Path $PSScriptRoot '../bin/release-downloads')
)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem
$Destination = [IO.Path]::GetFullPath($Destination)
$Cache = [IO.Path]::GetFullPath($Cache)
$licenses = Join-Path $Destination 'licenses'
[IO.Directory]::CreateDirectory($licenses) | Out-Null
[IO.Directory]::CreateDirectory($Cache) | Out-Null

function Get-VerifiedFile($Name, $Url, $Hash) {
    $file = Join-Path $Cache $Name
    if (!(Test-Path -LiteralPath $file -PathType Leaf)) {
        $partial = "$file.$([guid]::NewGuid()).part"
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile $partial
            if ((Get-FileHash -LiteralPath $partial).Hash -ne $Hash) { throw "Checksum mismatch: $Url" }
            [IO.File]::Move($partial, $file)
        } finally {
            if ([IO.File]::Exists($partial)) { [IO.File]::Delete($partial) }
        }
    }
    if ((Get-FileHash -LiteralPath $file).Hash -ne $Hash) { throw "Checksum mismatch: $file" }
    return $file
}

function Copy-Entry($Archive, $Entry, $Target) {
    $item = $Archive.GetEntry($Entry)
    if ($null -eq $item) { throw "Missing archive entry $Entry" }
    [IO.Compression.ZipFileExtensions]::ExtractToFile($item, $Target, $true)
}

$onnxLibraries = @('onnxruntime.dll', 'onnxruntime_providers_shared.dll')
if ($CUDA) {
    $onnx = Get-VerifiedFile 'onnx-gpu.nupkg' 'https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime.gpu.windows/1.26.0/microsoft.ml.onnxruntime.gpu.windows.1.26.0.nupkg' '2820b8cca24b7c2817f28aa6ea8774a5c519295caa7447b86d190c7079aabf0f'
    $onnxLibraries += 'onnxruntime_providers_cuda.dll'
} else {
    $onnx = Get-VerifiedFile 'onnx.zip' 'https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/1.26.0/microsoft.ml.onnxruntime.1.26.0.nupkg' '50cc3772668f04b8373ad65a36793f94699bc4e818f6e691fc68f1578c38ce42'
    # Keep a reused preparation directory consistent when switching to CPU.
    [IO.File]::Delete((Join-Path $Destination 'onnxruntime_providers_cuda.dll'))
}
$archive = [IO.Compression.ZipFile]::OpenRead($onnx)
try {
    foreach ($name in $onnxLibraries) {
        Copy-Entry $archive "runtimes/win-x64/native/$name" (Join-Path $Destination $name)
    }
    Copy-Entry $archive 'LICENSE' (Join-Path $licenses 'onnxruntime-LICENSE.txt')
    Copy-Entry $archive 'ThirdPartyNotices.txt' (Join-Path $licenses 'onnxruntime-ThirdPartyNotices.txt')
} finally { $archive.Dispose() }

$llama = Get-VerifiedFile 'llama.zip' 'https://github.com/ggml-org/llama.cpp/releases/download/b12977/llama-b12977-bin-win-cpu-x64.zip' '1c61e1b217253870cd32b1f8b066c8d9873776b30a3f26720f33468361dd78f8'
$archive = [IO.Compression.ZipFile]::OpenRead($llama)
try {
    foreach ($item in $archive.Entries) {
        if ($item.FullName -match '^(ggml(-base|-cpu-[a-z0-9]+)?|llama|mtmd|libomp)\.dll$') {
            Copy-Entry $archive $item.FullName (Join-Path $Destination $item.Name)
        }
    }
    Copy-Entry $archive 'LICENSE-LLVM-OpenMP' (Join-Path $licenses 'LLVM-OpenMP.txt')
} finally { $archive.Dispose() }
$license = Get-VerifiedFile 'llama-LICENSE' 'https://raw.githubusercontent.com/ggml-org/llama.cpp/b12977/LICENSE' '94f29bbed6a22c35b992c5c6ebf0e7c92f13b836b90f36f461c9cf2f0f1d010d'
Copy-Item -LiteralPath $license -Destination (Join-Path $licenses 'llama-LICENSE.txt') -Force

$ffmpeg = Get-VerifiedFile 'ffmpeg.zip' 'https://github.com/GyanD/codexffmpeg/releases/download/9.1/ffmpeg-9.1-essentials_build.zip' 'b9bbbb3acece000cbeec994f856649354e52c773807841e78908374b24d658fd'
$archive = [IO.Compression.ZipFile]::OpenRead($ffmpeg)
try {
    foreach ($name in 'ffmpeg.exe', 'ffprobe.exe') {
        Copy-Entry $archive "ffmpeg-9.1-essentials_build/bin/$name" (Join-Path $Destination $name)
    }
    Copy-Entry $archive 'ffmpeg-9.1-essentials_build/LICENSE' (Join-Path $licenses 'ffmpeg-LICENSE.txt')
} finally { $archive.Dispose() }
