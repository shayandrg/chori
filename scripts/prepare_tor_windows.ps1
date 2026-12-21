param(
    [string]$Installer,
    [string]$SevenZip = '7z.exe',
    [string]$Destination = (Join-Path $PSScriptRoot '..\core\build\tor')
)

$ErrorActionPreference = 'Stop'
$version = '16.0.3'
$name = "tor-browser-windows-x86_64-portable-$version.exe"
$expected = '824EECB64BEA43D9F312F375D8601563958493909FFD6C3F2372BCC13DA5284A'
if (!$Installer) {
    $Installer = Join-Path ([IO.Path]::GetTempPath()) $name
    if (!(Test-Path -LiteralPath $Installer)) {
        Invoke-WebRequest "https://archive.torproject.org/tor-package-archive/torbrowser/$version/$name" -OutFile $Installer
    }
}
if ((Get-FileHash -LiteralPath $Installer -Algorithm SHA256).Hash -ne $expected) {
    throw 'Unexpected Tor installer checksum'
}
# Use Tor Browser's own transport client and matching bridge catalogue.
$stage = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
try {
    & $SevenZip e $Installer 'Browser\omni.ja' "-o$stage" -y
    if ($LASTEXITCODE -ne 0) { throw 'Browser archive extraction failed' }
    & $SevenZip e "$stage\omni.ja" 'chrome\toolkit\content\global\pt_config.json' "-o$Destination" -y
    if ($LASTEXITCODE -ne 0 -or !(Test-Path "$Destination\pt_config.json")) { throw 'Tor bridge catalogue missing' }
} finally {
    Remove-Item -LiteralPath "$stage\omni.ja" -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath $stage) { [IO.Directory]::Delete($stage) }
}
& $SevenZip e $Installer 'Browser\TorBrowser\Tor\tor.exe' 'Browser\TorBrowser\Tor\PluggableTransports\lyrebird.exe' 'Browser\TorBrowser\Tor\geoip' 'Browser\TorBrowser\Tor\geoip6' "-o$Destination" -y
if ($LASTEXITCODE -ne 0 -or !(Test-Path "$Destination\tor.exe") -or !(Test-Path "$Destination\lyrebird.exe")) { throw 'Tor extraction failed' }
& $SevenZip e $Installer 'Browser\TorBrowser\Docs\Licenses\*.txt' "-o$Destination\licenses" -y
if ($LASTEXITCODE -ne 0 -or !(Test-Path "$Destination\licenses\tor.txt")) { throw 'Tor notices missing' }
