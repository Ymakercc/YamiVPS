# Offline preflight only. Never runs, downloads or replaces the candidate.
param(
    [Parameter(Mandatory)][string]$Candidate,
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$ExpectedHash,
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$PublisherCertificateHash,
    [Parameter(Mandatory)][version]$InstalledVersion,
    [Parameter(Mandatory)][version]$ExpectedVersion
)
$ErrorActionPreference='Stop'
$file=Get-Item -LiteralPath $Candidate
if ($file.Extension -ne '.exe' -or $file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) {throw '需要本地普通 EXE 文件'}
if ((Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash -ne $ExpectedHash) {throw '文件校验值不匹配'}
$auth=Get-AuthenticodeSignature -LiteralPath $file.FullName
if ($auth.Status -ne 'Valid' -or !$auth.SignerCertificate) {throw '拒绝未签名或签名无效的更新'}
$pin=$auth.SignerCertificate.GetCertHashString([Security.Cryptography.HashAlgorithmName]::SHA256)
if ($pin -ne $PublisherCertificateHash) {throw '发布证书不匹配'}
if ($ExpectedVersion -le $InstalledVersion -or $file.VersionInfo.ProductName -ne 'YamiVPS' -or [version]$file.VersionInfo.FileVersion -ne $ExpectedVersion) {throw '更新版本或产品标识不匹配'}
if ((Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256).Hash -ne $ExpectedHash) {throw '校验期间文件发生变化'}
Write-Output '已通过更新预检。尚未执行安装。'
