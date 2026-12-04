param([string]$Version = "dev")

$ErrorActionPreference = "Stop"
if ($Version -notmatch '^[a-zA-Z0-9._+-]+$') { throw "Invalid version string" }
Push-Location (Join-Path $PSScriptRoot '..')
try {
    $env:CGO_ENABLED = '1'
    $env:GOEXPERIMENT = 'jsonv2'
    New-Item -ItemType Directory -Path bin -Force | Out-Null
    go build -tags sqlite_fts5 -ldflags "-X main.version=$Version" -o bin/prism.exe ./cmd/prism
    if ($LASTEXITCODE -ne 0) { throw "Prism build failed ($LASTEXITCODE)" }
} finally {
    Pop-Location
}

