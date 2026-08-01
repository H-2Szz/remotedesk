$ErrorActionPreference = 'Stop'

$expectedDirectory = [System.IO.Path]::GetFullPath((Join-Path $env:LOCALAPPDATA 'Programs\RemoteDesk'))
$scriptDirectory = [System.IO.Path]::GetFullPath($PSScriptRoot)
if ($scriptDirectory -ne $expectedDirectory) {
    throw "Refusing to uninstall from unexpected directory: $scriptDirectory"
}

$installedExe = Join-Path $expectedDirectory 'RemoteDesk.exe'
Get-Process -Name 'RemoteDesk' -ErrorAction SilentlyContinue | Where-Object {
    try { $_.Path -and ([System.IO.Path]::GetFullPath($_.Path) -eq $installedExe) } catch { $false }
} | Stop-Process -Force

$startMenuDirectory = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\RemoteDesk'
$desktopShortcut = Join-Path ([Environment]::GetFolderPath('Desktop')) 'RemoteDesk.lnk'
if (Test-Path -LiteralPath $startMenuDirectory) {
    Remove-Item -LiteralPath $startMenuDirectory -Recurse -Force
}
if (Test-Path -LiteralPath $desktopShortcut) {
    Remove-Item -LiteralPath $desktopShortcut -Force
}
Remove-Item -LiteralPath 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteDesk' -Recurse -Force -ErrorAction SilentlyContinue

if (Test-Path -LiteralPath $installedExe) {
    Remove-Item -LiteralPath $installedExe -Force
}
Write-Host 'RemoteDesk has been uninstalled. The remaining empty directory can be removed manually.'
