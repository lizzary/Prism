param([string]$Version = (Get-Content (Join-Path $PSScriptRoot '../VERSION') -Raw).Trim(),
      [string]$Output = 'bin/prism.exe')

$ErrorActionPreference = "Stop"
if ($Version -notmatch '^[a-zA-Z0-9._+-]+$') { throw "Invalid version string" }
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $env:CGO_ENABLED = '1'
    $env:GOEXPERIMENT = 'jsonv2'
    New-Item -ItemType Directory -Path bin -Force | Out-Null
    go build -trimpath -tags sqlite_fts5 -ldflags "-X main.version=$Version" -o $Output ./cmd/prism
    if ($LASTEXITCODE -ne 0) { throw "Prism build failed ($LASTEXITCODE)" }
} finally {
    Pop-Location
}

