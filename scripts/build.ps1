param()

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$projectGo = Join-Path $projectRoot '.tools\go\bin\go.exe'
if (Test-Path -LiteralPath $projectGo -PathType Leaf) {
    $go = $projectGo
} else {
    $goCommand = Get-Command go -CommandType Application -ErrorAction SilentlyContinue
    if ($null -eq $goCommand) {
        throw 'Go 1.26.x was not found. Install Go and add it to PATH, or place it at .tools\go\bin\go.exe.'
    }
    $go = $goCommand.Source
}
$versionFile = Join-Path $projectRoot 'internal\clientversion\VERSION'
if (-not (Test-Path -LiteralPath $versionFile -PathType Leaf)) {
    throw "RemoteDesk version file was not found at $versionFile"
}
$clientVersion = (Get-Content -LiteralPath $versionFile -Raw).Trim()
if ([string]::IsNullOrWhiteSpace($clientVersion)) {
    throw 'RemoteDesk version is empty.'
}
$clientFileName = "RemoteDesk-v$clientVersion.exe"

$env:GOTOOLCHAIN = 'local'
$env:GOCACHE = Join-Path $env:TEMP 'remotedesk-go-cache'
$env:GOMODCACHE = Join-Path $projectRoot '.cache\gomod'
$env:GOTMPDIR = Join-Path $env:TEMP 'remotedesk-go-tmp'

Write-Host "Using Go toolchain: $go"

& $go test -mod=readonly ./...
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$windowsOutput = Join-Path $projectRoot 'dist\windows-amd64'
$linuxOutput = Join-Path $projectRoot 'dist\linux-amd64'
New-Item -ItemType Directory -Force -Path $windowsOutput, $linuxOutput | Out-Null

$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
& $go build -mod=readonly -trimpath -ldflags '-s -w -H=windowsgui' -o (Join-Path $windowsOutput $clientFileName) ./cmd/remotedesk
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
& $go build -mod=readonly -trimpath -ldflags '-s -w' -o (Join-Path $linuxOutput 'remotedesk-server') ./cmd/remotedesk-server
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "Built $windowsOutput\$clientFileName"
Write-Host "Built $linuxOutput\remotedesk-server"
