param([string]$Version = (Get-Content (Join-Path $PSScriptRoot '../VERSION') -Raw).Trim(),
      [string]$Output = 'bin/prism.exe',
      [switch]$Vet)

$ErrorActionPreference = "Stop"
if ($Version -notmatch '^[a-zA-Z0-9._+-]+$') { throw "Invalid version string" }
$previousCppFlags = $env:CGO_CPPFLAGS
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $env:CGO_ENABLED = '1'
    $env:GOEXPERIMENT = 'jsonv2'
    $sqliteDir = go list -f '{{.Dir}}' github.com/mattn/go-sqlite3
    if ($LASTEXITCODE -ne 0) { throw 'Cannot locate the Go SQLite driver headers' }
    $onnxDir = go list -f '{{.Dir}}' github.com/yalue/onnxruntime_go
    if ($LASTEXITCODE -ne 0) { throw 'Cannot locate the ONNX Runtime C API headers' }
    $cppFlags = go env CGO_CPPFLAGS
    if ($LASTEXITCODE -ne 0) { throw 'Cannot read CGO_CPPFLAGS' }
    $includeDir = Join-Path $PSScriptRoot 'sqlite-include'
    $env:CGO_CPPFLAGS = ('"-I{0}" "-I{1}" "-I{2}" {3}' -f $includeDir, $sqliteDir, $onnxDir, $cppFlags).TrimEnd()

    if ($Vet) {
        go vet -tags sqlite_fts5 ./...
        if ($LASTEXITCODE -ne 0) { throw "Prism vet failed ($LASTEXITCODE)" }
    }
    New-Item -ItemType Directory -Path bin -Force | Out-Null
    go build -trimpath -tags sqlite_fts5 -ldflags "-X main.version=$Version" -o $Output ./cmd/prism
    if ($LASTEXITCODE -ne 0) { throw "Prism build failed ($LASTEXITCODE)" }
} finally {
    $env:CGO_CPPFLAGS = $previousCppFlags
    Pop-Location
}

