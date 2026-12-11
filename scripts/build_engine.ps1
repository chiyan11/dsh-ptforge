# Build the Go engine and place it where the DSH plugin looks for it.
#
#   powershell -ExecutionPolicy Bypass -File scripts/build_engine.ps1
#
# The Go engine is optional: the plugin falls back to the bundled Python engine
# when the binary is absent. See docs/GO-ENGINE.md.
param(
    [string]$Destination = ""
)

$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$engine = Join-Path $root "goengine"

Push-Location $engine
try {
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }
    go build -trimpath -ldflags "-s -w" -o "ptforge-go.exe" .
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
} finally {
    Pop-Location
}

$target = if ($Destination) { $Destination } else { Join-Path $root "packages\dsh-ptforge\bin" }
New-Item -ItemType Directory -Force -Path $target | Out-Null
Copy-Item (Join-Path $engine "ptforge-go.exe") (Join-Path $target "ptforge-go.exe") -Force
Write-Host "go engine -> $(Join-Path $target 'ptforge-go.exe')"
