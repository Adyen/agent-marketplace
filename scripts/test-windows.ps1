#Requires -Version 7.0
$ErrorActionPreference = 'Stop'
if (-not $IsWindows -or [Runtime.InteropServices.RuntimeInformation]::OSArchitecture -ne [Runtime.InteropServices.Architecture]::X64) {
    throw 'The contribution check requires native Windows x64. Cross-builds and WSL do not qualify.'
}
Set-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
$env:GOFLAGS = ''
go run ./tools/witness-check -windows-contribution
exit $LASTEXITCODE
