<#
.SYNOPSIS
    Builds vsmonitor and stages a distributable zip.

.DESCRIPTION
    Produces dist\vsmonitor-<version>-<os>-<arch>.zip containing the binary,
    the example config and the README. Secrets never enter the package: the
    real config.json and servers.json are deliberately not copied.

.EXAMPLE
    .\build.ps1 -Version 1.0.0
    .\build.ps1 -Version 1.0.0 -Os linux
#>
[CmdletBinding()]
param(
    [string] $Version = "dev",
    [ValidateSet("windows", "linux", "darwin")]
    [string] $Os = "windows",
    [ValidateSet("amd64", "arm64")]
    [string] $Arch = "amd64"
)

$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

Write-Host "Testing..." -ForegroundColor Cyan
go test ./...
if ($LASTEXITCODE -ne 0) { throw "tests failed; not building a release" }

$name = if ($Os -eq "windows") { "vsmonitor.exe" } else { "vsmonitor" }
$stage = Join-Path "dist" "vsmonitor-$Version-$Os-$Arch"

if (Test-Path $stage) { Remove-Item $stage -Recurse -Force }
New-Item -ItemType Directory -Path $stage -Force | Out-Null

Write-Host "Building $Os/$Arch..." -ForegroundColor Cyan
$env:GOOS = $Os
$env:GOARCH = $Arch
$env:CGO_ENABLED = "0"

# -s -w strip the symbol table and DWARF data, roughly halving the binary.
go build -trimpath -ldflags "-s -w -X main.version=$Version" -o (Join-Path $stage $name) ./cmd/vsmonitor
if ($LASTEXITCODE -ne 0) { throw "build failed" }

Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED

# Ship the example config only. config.json holds a bot token and
# servers.json holds someone else's channel ids.
Copy-Item "config.example.json" $stage
Copy-Item "README.md" $stage

$zip = "dist\vsmonitor-$Version-$Os-$Arch.zip"
if (Test-Path $zip) { Remove-Item $zip -Force }
Compress-Archive -Path "$stage\*" -DestinationPath $zip

$size = [math]::Round((Get-Item $zip).Length / 1MB, 1)
Write-Host "`nPackaged $zip ($size MB)" -ForegroundColor Green
Get-ChildItem $stage | Select-Object Name, @{n = "Size"; e = { "{0:N0} KB" -f ($_.Length / 1KB) } } | Format-Table -AutoSize
