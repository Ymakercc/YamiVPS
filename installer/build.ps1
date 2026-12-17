# Package the existing desktop image. In a release build sign the desktop first,
# supply the independently verified DER SHA-256 pin, then sign the output setup.
param([string]$PublisherSHA256='')
$ErrorActionPreference='Stop'
if($PublisherSHA256 -and $PublisherSHA256 -cnotmatch '\A[0-9A-Fa-f]{64}\z'){throw 'Invalid publisher pin'}
Push-Location (Split-Path $PSScriptRoot)
try {
    $compiler=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
    $app=(Resolve-Path 'build/YamiVPS-M6.5.1.exe').Path
    $info=(Get-Item -LiteralPath $app).VersionInfo
    if($info.ProductName -ne 'YamiVPS' -or $info.FileDescription -ne 'YamiVPS Desktop' -or $info.FileVersion -ne '6.5.1.0'){throw 'Unexpected desktop version'}
    $hash=(Get-FileHash -LiteralPath $app).Hash
    $dir=(Resolve-Path 'build').Path
    $meta=Join-Path $dir 'Package.cs'
    $setup=Join-Path $dir 'YamiVPS-M6.5.1-Setup.exe'
    $test=Join-Path $dir 'M6.5.1-PackageTests.exe'
    $pin=$PublisherSHA256.ToUpperInvariant()
    "static class Package { internal static readonly string Hash=`"$hash`", Pin=`"$pin`"; }" | Set-Content -LiteralPath $meta -Encoding ascii
    $common=@('/nologo','/utf8output','/codepage:65001','/platform:x64','/optimize+','/warnaserror+',"/resource:$app,Desktop",$meta)
    foreach($name in 'Trust','Installer','Setup'){ $common+=(Resolve-Path "installer/$name.cs").Path }
    & $compiler /target:exe /main:PackageTests "/out:$test" @common (Resolve-Path 'installer/Tests.cs').Path
    if($LASTEXITCODE){throw 'Cannot compile installer tests'}
    & $test
    if($LASTEXITCODE){throw 'Installer tests failed'}
    & $compiler /target:winexe "/out:$setup" @common
    if($LASTEXITCODE -or (Get-FileHash -LiteralPath $app).Hash -ne $hash){throw 'Installer packaging failed'}
    Get-FileHash -LiteralPath $setup | Format-List Hash,Path
} finally { Pop-Location }
