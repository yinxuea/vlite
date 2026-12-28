# Build the optimized release binary (pure Go, no cgo).
#
# Size flags (measured on Win11 x64, Go 1.27.3):
#   -trimpath                     strip local filesystem paths (reproducible builds)
#   -tags mygo_noinspector,...    MyGo production tags: drop UI inspector (~1.3 MB)
#                                 and native library downloader / HTTP (~40 KB)
#   -gcflags all=-l               disable inlining (~0.7 MB)
#   -ldflags "-s -w"              drop DWARF + symbol table (~6.4 MB)
#   -ldflags "-H=windowsgui"      GUI subsystem, no console window (same as mygo build)
#   -ldflags "-X ...production=1" MyGo production mode (same as mygo build)
#
# Baseline `go build -o vlite.exe`: ~20.1 MiB; with these flags: ~12.1 MiB (-40%).
#
# Usage: powershell -ExecutionPolicy Bypass -File scripts/build_release.ps1
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

$env:CGO_ENABLED = '0'
go build `
  -trimpath `
  -tags 'mygo_noinspector,mygo_nodownload' `
  -gcflags 'all=-l' `
  -ldflags '-s -w -H=windowsgui -X github.com/egoist/mygo.production=1' `
  -o 'vlite.exe' ./cmd/vlite-go

if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Get-Item 'vlite.exe' | Select-Object Name, Length | Format-Table -AutoSize
