# Builds InstCC and packs it for release into dist/release:
# a zip with the executable and the license files, and its SHA-256 checksum.
param([Parameter(Mandatory)][string]$Version)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location (Split-Path $PSScriptRoot)

$release = 'dist/release'
$stage = 'dist/stage'
Remove-Item $release, $stage -Recurse -Force -ErrorAction Ignore
New-Item -ItemType Directory $release, "$stage/dictionary" | Out-Null

$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
go build -trimpath -ldflags='-s -w -H=windowsgui' -o "$stage/InstCC.exe" .
Copy-Item LICENSE, THIRD_PARTY_NOTICES.md $stage
Copy-Item dictionary/LICENSE "$stage/dictionary"

$zip = "$release/InstCC-$Version-windows-x64.zip"
Compress-Archive "$stage/*" $zip
$hash = (Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()
"$hash  $(Split-Path $zip -Leaf)`n" | Set-Content "$zip.sha256" -NoNewline
Get-ChildItem $release | Select-Object Name, Length
