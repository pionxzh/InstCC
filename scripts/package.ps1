# Builds InstCC for release into dist/release: the executable, its SHA-256
# checksum, and the license texts that must accompany it.
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
Set-Location (Split-Path $PSScriptRoot)

$release = 'dist/release'
Remove-Item $release -Recurse -Force -ErrorAction Ignore
New-Item -ItemType Directory $release | Out-Null

$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
go build -trimpath -ldflags='-s -w -H=windowsgui' -o "$release/InstCC.exe" .

$hash = (Get-FileHash "$release/InstCC.exe" -Algorithm SHA256).Hash.ToLower()
"$hash  InstCC.exe`n" | Set-Content "$release/InstCC.exe.sha256" -NoNewline

$separator = "`n" + '=' * 80 + "`n"
$texts = 'LICENSE', 'THIRD_PARTY_NOTICES.md', 'dictionary/LICENSE' | ForEach-Object { "$_`n`n" + (Get-Content $_ -Raw) }
$texts -join $separator | Set-Content "$release/LICENSES.txt" -NoNewline

Get-ChildItem $release | Select-Object Name, Length
