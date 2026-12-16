param([string]$OutputPath = 'bin/aegis-windows-amd64.exe')

# The GUI subsystem keeps Explorer from creating a terminal before main runs.
$ErrorActionPreference = 'Stop'
$previous = @($env:GOOS, $env:GOARCH, $env:CGO_ENABLED)
Push-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)
try {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    go build -mod=readonly -trimpath -ldflags='-H=windowsgui -s -w' -o $OutputPath ./cmd/aegis
    if ($LASTEXITCODE -ne 0) { throw "Windows build failed ($LASTEXITCODE)" }
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $previous
    Pop-Location
}
