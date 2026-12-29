# Generate the Windows resource .syso (icon + manifest + version info).
#
# Why: mygo build injects icon resources into the exe, but plain `go build` and
# `go run -tags dev` do NOT -- the taskbar, Alt-Tab and file associations
# (DefaultIcon = exe,0) then show the default icon. Committing this .syso under
# cmd/vlite-go/ makes every build link it, so the icon is always in place.
# mygo build also detects this non-mygo-prefixed syso and uses it as-is.
#
# Re-run when: assets/vlite.ico or internal/core/version.go changes.
# Requires: windres (MinGW / MSYS2 / WinGet mingw). Auto-detected below.
# Usage: powershell -ExecutionPolicy Bypass -File scripts/gen_resources.ps1

$ErrorActionPreference = "Stop"

$root    = Split-Path -Parent $PSScriptRoot
$ico     = Join-Path $root "assets/vlite.ico"
$verFile = Join-Path $root "internal/core/version.go"
$out     = Join-Path $root "cmd/vlite-go/vlite_resources.syso"

if (-not (Test-Path $ico)) { throw "Icon not found: $ico (run scripts/gen_icon.py first)" }

# Version comes from internal/core/version.go (single source of truth).
$match = Select-String -Path $verFile -Pattern 'const Version\s*=\s*"([^"]+)"'
if (-not $match) { throw "Cannot read version from $verFile" }
$ver = $match.Matches[0].Groups[1].Value
# FILEVERSION and the manifest version must be numeric: strip the -N hotfix / -beta prerelease
# suffix; the FileVersion/ProductVersion strings keep the full version.
$verCore = ($ver -split '-')[0]
$parts = $verCore.Split('.')
while ($parts.Count -lt 4) { $parts += "0" }
if ($parts.Count -gt 4) { $parts = $parts[0..3] }
$verNums = $parts -join ','
$assemblyVer = $parts -join '.'

# Locate windres: PATH -> WinGet mingw -> common MSYS2 paths.
$windres = (Get-Command windres -ErrorAction SilentlyContinue).Source
if (-not $windres) {
    $winget = Get-ChildItem "$env:LOCALAPPDATA\Microsoft\WinGet\Packages\BrechtSanders.WinLibs.POSIX.UCRT_*\mingw64\bin\windres.exe" -ErrorAction SilentlyContinue |
        Select-Object -First 1
    $candidates = @($winget.FullName, "C:\msys64\mingw64\bin\windres.exe", "C:\MinGW\bin\windres.exe")
    $windres = $candidates | Where-Object { $_ -and (Test-Path $_) } | Select-Object -First 1
}
if (-not $windres) { throw "windres not found; install MinGW/MSYS2 or add windres.exe to PATH" }

$manifest = @"
<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="com.vlite.viewer" version="$assemblyVer" processorArchitecture="*"/>
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/pm</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <activeCodePage xmlns="http://schemas.microsoft.com/SMI/2019/WindowsSettings">UTF-8</activeCodePage>
    </windowsSettings>
  </application>
</assembly>
"@

$rc = @"
#include <winver.h>

// MyGoIdentifier 告诉 MyGo「这是 mygo 打包的应用」，并作为单实例锁的 identifier。
// 必须与 mygo.json 的 identifier 一致，否则 mygo build 产物与普通 go build 产物
// 会各自持有一把锁，双击开图时另起一个底座而不是转发给已运行实例。

1 ICON "vlite.ico"
1 24 "manifest.xml"

VS_VERSION_INFO VERSIONINFO
 FILEVERSION    $verNums
 PRODUCTVERSION $verNums
 FILEFLAGSMASK  0x3fL
 FILEOS         VOS_NT_WINDOWS32
 FILETYPE       VFT_APP
 FILESUBTYPE    VFT2_UNKNOWN
BEGIN
  BLOCK "StringFileInfo"
  BEGIN
    BLOCK "040904b0"
    BEGIN
      VALUE "CompanyName",      "VLite"
      VALUE "FileDescription",  "VLite"
      VALUE "FileVersion",      "$ver"
      VALUE "InternalName",     "vlite.exe"
      VALUE "LegalCopyright",   "VLite"
      VALUE "OriginalFilename", "vlite.exe"
      VALUE "ProductName",      "VLite"
      VALUE "ProductVersion",   "$ver"
      VALUE "MyGoIdentifier",   "com.vlite.viewer"
    END
  END
  BLOCK "VarFileInfo"
  BEGIN
    VALUE "Translation", 0x409, 1200
  END
END
"@

# windres resolves ICON/manifest references relative to the .rc location.
$tmp = Join-Path $env:TEMP ("vlite-res-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
    Copy-Item $ico (Join-Path $tmp "vlite.ico") -Force
    $rcPath = Join-Path $tmp "resources.rc"
    [IO.File]::WriteAllText($rcPath, $rc, [Text.UTF8Encoding]::new($false))
    [IO.File]::WriteAllText((Join-Path $tmp "manifest.xml"), $manifest, [Text.UTF8Encoding]::new($false))

    & $windres -i $rcPath -o $out -O coff
    if ($LASTEXITCODE -ne 0) { throw "windres failed (exit $LASTEXITCODE)" }
    Write-Host "Generated $out (version $ver, icon assets/vlite.ico)"
} finally {
    Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
}
