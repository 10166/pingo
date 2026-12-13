[CmdletBinding()]
param([ValidateSet("amd64","arm64")][string]$Arch="amd64")

$ErrorActionPreference = "Stop"
Push-Location (Split-Path -Parent $PSScriptRoot)
$oldCgo = $env:CGO_ENABLED
try {
    $env:CGO_ENABLED = "0"
    $cfg = Get-Content -LiteralPath mygo.json -Raw -Encoding UTF8 | ConvertFrom-Json
    $version = $cfg.version
    go run ./scripts/gen-icons
    if ($LASTEXITCODE) { throw "Icon generation failed" }
    go tool mygo build -platform "windows/$Arch" -o dist
    if ($LASTEXITCODE) { throw "MyGo build failed" }
    $out = Join-Path $PWD "dist/windows-$Arch"
    $exe = Join-Path $out "PinGo.exe"
    $installer = Join-Path $out "pingo-setup-$version-$Arch.exe"
    $zip = Join-Path $out "PinGo-v$version-windows-$Arch.zip"
    if (!(Test-Path -LiteralPath $installer) -or !(Test-Path -LiteralPath $exe)) {
        throw "Missing installer or executable"
    }
    Compress-Archive -LiteralPath $exe -DestinationPath $zip -Force
    $files = @($installer, $exe, $zip)
    if ($env:MYGO_UPDATER_PRIVATE_KEY) {
        $files += Join-Path $out "update-windows-$Arch.json"
        $files += Join-Path $out "pingo-$version-windows-$Arch.tar.gz"
    }
    Get-Item -LiteralPath $files | Select-Object FullName,Length
} finally {
    $env:CGO_ENABLED = $oldCgo
    Pop-Location
}
