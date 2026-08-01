param(
    [string]$SourceExe = '',
    [switch]$Launch
)

$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path -Parent $PSScriptRoot
$versionFile = Join-Path $projectRoot 'internal\clientversion\VERSION'
if (-not (Test-Path -LiteralPath $versionFile -PathType Leaf)) {
    throw "RemoteDesk version file was not found at $versionFile"
}
$displayVersion = (Get-Content -LiteralPath $versionFile -Raw).Trim()
if ([string]::IsNullOrWhiteSpace($displayVersion)) {
    throw 'RemoteDesk version is empty.'
}
$clientFileName = "RemoteDesk-v$displayVersion.exe"
if ([string]::IsNullOrWhiteSpace($SourceExe)) {
    $SourceExe = Join-Path $projectRoot "dist\windows-amd64\$clientFileName"
}
$SourceExe = [System.IO.Path]::GetFullPath($SourceExe)
if (-not (Test-Path -LiteralPath $SourceExe -PathType Leaf)) {
    throw "RemoteDesk executable was not found at $SourceExe"
}

$installDirectory = Join-Path $env:LOCALAPPDATA 'Programs\RemoteDesk'
$installedExe = Join-Path $installDirectory 'RemoteDesk.exe'
$installedUninstaller = Join-Path $installDirectory 'Uninstall-RemoteDesk.ps1'
$startMenuDirectory = Join-Path $env:APPDATA 'Microsoft\Windows\Start Menu\Programs\RemoteDesk'
$startMenuShortcut = Join-Path $startMenuDirectory 'RemoteDesk.lnk'
$uninstallShortcut = Join-Path $startMenuDirectory 'Uninstall RemoteDesk.lnk'
$desktopShortcut = Join-Path ([Environment]::GetFolderPath('Desktop')) 'RemoteDesk.lnk'

$runningInstalled = Get-Process -Name 'RemoteDesk' -ErrorAction SilentlyContinue | Where-Object {
    try { $_.Path -and ([System.IO.Path]::GetFullPath($_.Path) -eq $installedExe) } catch { $false }
}
if ($runningInstalled) {
    throw 'RemoteDesk is running. Close it before installing or upgrading.'
}

New-Item -ItemType Directory -Force -Path $installDirectory, $startMenuDirectory | Out-Null
Copy-Item -LiteralPath $SourceExe -Destination $installedExe -Force
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'uninstall-local.ps1') -Destination $installedUninstaller -Force

$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($startMenuShortcut)
$shortcut.TargetPath = $installedExe
$shortcut.WorkingDirectory = $installDirectory
$shortcut.Description = 'RemoteDesk remote desktop'
$shortcut.Save()

$shortcut = $shell.CreateShortcut($desktopShortcut)
$shortcut.TargetPath = $installedExe
$shortcut.WorkingDirectory = $installDirectory
$shortcut.Description = 'RemoteDesk remote desktop'
$shortcut.Save()

$powershellExe = Join-Path $PSHOME 'powershell.exe'
$shortcut = $shell.CreateShortcut($uninstallShortcut)
$shortcut.TargetPath = $powershellExe
$shortcut.Arguments = "-NoProfile -ExecutionPolicy Bypass -File `"$installedUninstaller`""
$shortcut.WorkingDirectory = $installDirectory
$shortcut.Description = 'Uninstall RemoteDesk'
$shortcut.Save()

$uninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\RemoteDesk'
New-Item -Path $uninstallKey -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name DisplayName -Value 'RemoteDesk' -PropertyType String -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name DisplayVersion -Value $displayVersion -PropertyType String -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name Publisher -Value 'RemoteDesk' -PropertyType String -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name InstallLocation -Value $installDirectory -PropertyType String -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name DisplayIcon -Value $installedExe -PropertyType String -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name UninstallString -Value "`"$powershellExe`" -NoProfile -ExecutionPolicy Bypass -File `"$installedUninstaller`"" -PropertyType String -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name NoModify -Value 1 -PropertyType DWord -Force | Out-Null
New-ItemProperty -Path $uninstallKey -Name NoRepair -Value 1 -PropertyType DWord -Force | Out-Null

Write-Host "RemoteDesk installed at $installedExe"
if ($Launch) {
    Start-Process -FilePath $installedExe -WorkingDirectory $installDirectory
}
