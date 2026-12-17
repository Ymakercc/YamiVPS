# PowerShell 7. Uses a staging directory under build/, never installs a package.
param([switch]$Desktop,[switch]$Outages)
$ErrorActionPreference='Stop'
Push-Location (Split-Path $PSScriptRoot)
$oldOutages=$env:YAMI_OUTAGES
$oldLab=$env:YAMI_LAB
$oldDeb=$env:YAMI_DEB
try {
    if (($Desktop -or $Outages) -and !(Test-Path 'cmd/yamivps/web/dist/index.html')) {
        throw 'Prepare desktop fixture assets first. See docs/development/build.md.'
    }
    $dir=New-Item -ItemType Directory -Force -Path 'build/ubuntu'
    $linux=(wsl.exe -d Ubuntu -- wslpath -a ($dir.FullName.Replace('\','/')) 2>$null).Trim()
    if ($LASTEXITCODE -or !$linux.StartsWith('/mnt/')) {throw 'WSL path unavailable'}
    $packages=@(
        @('o/openssh/openssh-server_9.6p1-3ubuntu13.20_amd64.deb','5d0d5eb672ddc27601e2da4e8465c5736dc73375a21bc1cd1834fcb08fb155bf'),
        @('t/tcp-wrappers/libwrap0_7.6.q-33_amd64.deb','36118b862539868408ee056411d6e470068d14c46e5296b29bfb744770f5d2ce')
    )
    foreach($pair in $packages){
        $name=Split-Path $pair[0] -Leaf
        $path=Join-Path $dir.FullName $name
        if (!(Test-Path -LiteralPath $path)) {
            Invoke-WebRequest "https://archive.ubuntu.com/ubuntu/pool/main/$($pair[0])" -OutFile $path
        }
        if ((Get-FileHash $path).Hash -ne $pair[1]) {throw "Checksum mismatch for $name"}
        wsl.exe -d Ubuntu --cd $linux -- dpkg-deb -x $name deb
        if ($LASTEXITCODE) {throw "Extract failed for $name"}
    }
    $env:YAMI_OUTAGES=$null
    $env:YAMI_LAB='1'
    $env:YAMI_DEB="$linux/deb"
    go test -timeout 180s -count=3 -v ./tests
    if ($LASTEXITCODE) {throw 'SSH fixture failed'}
    if ($Desktop) {
        go test -tags production -timeout 100s -count=1 -v ./cmd/yamivps
        if ($LASTEXITCODE) {throw 'M1 desktop fixture failed'}
    }
    if ($Outages) {
        $env:YAMI_OUTAGES='1'
        go test -tags production -timeout 160s -count=1 -run '^TestDesktopLab$' -v ./cmd/yamivps
        if ($LASTEXITCODE) {throw 'M1 outage test failed'}
    }
} finally {
    $env:YAMI_OUTAGES=$oldOutages
    $env:YAMI_LAB=$oldLab
    $env:YAMI_DEB=$oldDeb
    Pop-Location
}
