#Requires -Version 7.3
param([Parameter(Mandatory)][ValidateSet('yamivps-', 'yamivps-recovery-')][string]$Prefix)
$ErrorActionPreference = 'Stop'
# Isolate staged sources and test fixtures from inherited TEMP write grants.
$path = Join-Path ([IO.Path]::GetTempPath()) ($Prefix + [IO.Path]::GetRandomFileName())
if (Test-Path -LiteralPath $path) { throw 'Temporary directory collision' }
$dir = [IO.DirectoryInfo]::new($path)
$acl = [Security.AccessControl.DirectorySecurity]::new()
$acl.SetAccessRuleProtection($true, $false)
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User
$acl.SetOwner($sid)
$acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new($sid,'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
[IO.FileSystemAclExtensions]::Create($dir, $acl)
$dir.Refresh()
if (!$dir.Exists -or ($dir.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Invalid temporary directory' }
$dir
