# Internal build only. No vendor key is supplied by environment or CLI, so the
# result refuses to install until a separately reviewed signed release exists.
param([switch]$Preview)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
$compiler=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
$dir=(Resolve-Path 'build').Path
# Keep in step with Edition.cs. The test package only has to be newer.
$edition=if($Preview){@{App='YamiVPS-M9.0.exe';Setup='YamiVPS-M9.0-Setup.exe';Version='0.9.0.0';Next='0.9.1.0';Release='YamiVPS|preview|x64|preview-m90-workspace1|desktop'}}
    else{@{App='YamiVPS.exe';Setup='YamiVPS-Setup.exe';Version='1.0.0.0';Next='1.0.1.0';Release='YamiVPS|stable|x64|stable-workspace1|desktop'}}
$app=(Resolve-Path (Join-Path 'build' $edition.App)).Path
$version=(Get-Item -LiteralPath $app).VersionInfo
if ($version.FileVersion -cne $edition.Version -or $version.FileDescription -cne 'YamiVPS Desktop') {throw 'Wrong payload'}
$hash=(Get-FileHash -LiteralPath $app).Hash
$meta=Join-Path $dir 'CurrentPackage.cs'
$label=if($Preview){'M9.0'}else{(Get-Content -LiteralPath (Join-Path $PSScriptRoot 'preview.txt') -Raw).Trim()}
if($label -cnotmatch '\A(1\.0 RC[1-9][0-9]*|M9\.0)\z'){throw 'Invalid internal preview label'}
"static class Package { internal const string Preview=""$label""; internal static readonly string Hash=""$hash"", Pin=""""; }" | Set-Content -LiteralPath $meta -Encoding ascii
$descriptor=Join-Path $dir 'release.txt'
[IO.File]::WriteAllText($descriptor,"$($edition.Release)|$($edition.Version)|$((Get-Item $app).Length)|$hash",[Text.Encoding]::ASCII)
$common=@('/reference:System.Security.dll',"/resource:$descriptor,ReleaseInfo",'/nologo','/utf8output','/codepage:65001','/platform:x64','/optimize+','/warnaserror+',"/resource:$app,Desktop",$meta,(Join-Path $PSScriptRoot '../Trust.cs'))
if($Preview){$common+='/define:PREVIEW'}
foreach($source in 'Edition.cs','Files.cs','Windows.cs','Product.cs','Upgrade.cs','Glass.cs','TitleBar.cs','Wizard.cs'){$common+=Join-Path $PSScriptRoot $source}
# Give only this fresh test directory a private DACL. Never modify the parent.
$stage=Join-Path $dir ([Guid]::NewGuid().ToString('N'))
$acl=[Security.AccessControl.DirectorySecurity]::new()
$acl.SetAccessRuleProtection($true,$false)
$sid=[Security.Principal.WindowsIdentity]::GetCurrent().User
$acl.SetOwner($sid)
$acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($sid,'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
[IO.FileSystemAclExtensions]::Create([IO.DirectoryInfo]::new($stage),$acl)
$test=Join-Path $stage 'CurrentTests.exe'
$setup=Join-Path $stage 'YamiVPS-Setup.exe'
$icon=Join-Path $PSScriptRoot 'YamiVPS.ico'
& $compiler /target:winexe /main:Entry "/win32icon:$icon" "/out:$setup" @common
& $compiler /target:exe /main:Tests "/out:$test" @common (Join-Path $PSScriptRoot 'Tests.cs')
# Test-only inert assembly. Neither payload nor package is ever executed.
$stub=Join-Path $stage 'Next.cs'
$fixture=Join-Path $stage 'fixture.dll'
$next=Join-Path $stage 'next.exe'
$spec=Join-Path $stage 'test.txt'
[IO.File]::WriteAllText($stub,'public sealed class Fixture {}')
& $compiler /target:library /nologo /platform:x64 "/out:$fixture" $stub
[IO.File]::WriteAllText($spec,"$($edition.Release)|$($edition.Next)|$((Get-Item $fixture).Length)|$((Get-FileHash $fixture).Hash)",[Text.Encoding]::ASCII)
& $compiler /target:library /nologo /platform:x64 "/out:$next" "/resource:$fixture,Desktop" "/resource:$spec,ReleaseInfo" $stub
& $test $setup
if((Get-FileHash -LiteralPath $app).Hash -cne $hash){throw 'Payload changed'}
Copy-Item -LiteralPath $setup -Destination (Join-Path $dir $edition.Setup)
