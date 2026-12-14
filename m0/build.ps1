# M0 experimental build. Keep upstream sources and the module cache unchanged.
param([switch]$Baseline)
$ErrorActionPreference='Stop'
Push-Location (Split-Path $PSScriptRoot)
try {
    $build = New-Item -ItemType Directory -Force -Path 'build'
    $scratch=$null
    $flags = @('-tags','production','-trimpath','-buildvcs=false')
    $name='YamiVPS-M0.exe'
    if ($Baseline) {
        $name='baseline.exe'
    } else {
        $dir = go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v2
        if ($LASTEXITCODE -or !$dir) {throw 'Go module lookup failed'}
        $path = Join-Path $dir 'internal\frontend\desktop\windows\frontend.go'
        if ((Get-FileHash $path).Hash -ne '9598C7F21779E2332DB788A9E09F3B4856D563AB5FC2C93BF7035743B9D7BEFA') {throw 'Unexpected Wails source. Review before adapting.'}
        $source = [IO.File]::ReadAllText($path)
        $source = $source.Replace('chromium.SetGlobalPermission(edge.CoreWebView2PermissionStateAllow)','chromium.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)')
        $a = $source.IndexOf('uri, _ := req.GetUri()', $source.IndexOf('func (f *Frontend) processRequest('))
        $b = $source.IndexOf('webviewRequest, err := webview.NewRequest(', $a)
        if ($a -lt 0 -or $b -le $a) {throw 'Wails hook missing'}
        $policy = @"
uri, readErr := req.GetUri()
reqUri, err := url.ParseRequestURI(uri)
if readErr != nil || err != nil || reqUri.User != nil || reqUri.Scheme != f.startURL.Scheme || reqUri.Host != f.startURL.Host {
    denied, createErr := f.chromium.Environment().CreateWebResourceResponse(nil, 403, "Forbidden", "Cache-Control: no-store")
    if createErr != nil { panic("M0: cannot deny request") }
    defer denied.Release()
    if args.PutResponse(denied) != nil { panic("M0: failed to apply policy") }
    fmt.Println("M0: host returned local 403")
    return
}
"@
        $scratch=New-Item -ItemType Directory -Path (Join-Path $build.FullName ([guid]::NewGuid().ToString('N')))
        $fork=Join-Path $scratch.FullName 'wails'
        Copy-Item -LiteralPath $dir -Destination $fork -Recurse
        $replacement=Join-Path $fork 'internal\frontend\desktop\windows\frontend.go'
        (Get-Item $replacement).IsReadOnly=$false
        [IO.File]::WriteAllText($replacement, $source.Substring(0,$a)+$policy+[char]10+$source.Substring($b))
        $mod=Join-Path $scratch.FullName 'probe.mod'
        Copy-Item -LiteralPath go.mod -Destination $mod
        Copy-Item -LiteralPath go.sum -Destination (Join-Path $scratch.FullName 'probe.sum')
        go mod edit "-modfile=$mod" "-replace=github.com/wailsapp/wails/v2=$fork"
        if ($LASTEXITCODE) {throw 'Staging failed'}
        $flags += "-modfile=$mod"
    }
    $binary=Join-Path $build.FullName $name
    go build @flags -o $binary ./m0/window
    if ($LASTEXITCODE) {throw 'Probe build failed'}
    Get-FileHash $binary | Format-List Hash,Path
    & $binary --smoke
    if ($LASTEXITCODE) {throw 'Smoke failed'}
    $trace = & $binary --check-navigation
    if ($LASTEXITCODE) {throw 'Check failed'}
    $trace
    if ($Baseline) {
        if (!($trace -match '^BLOCK M1:')) {throw 'Baseline behavior changed'}
    } elseif (($trace -match '^BLOCK M1:') -or !($trace -match '^M0: host returned local 403')) {
        throw 'Host policy regression or inconclusive result'
    }
} finally {
    if ($scratch -and $scratch.Parent.FullName -eq $build.FullName -and $scratch.Name -match '^[0-9a-f]{32}$') {
        Remove-Item -LiteralPath $scratch.FullName -Recurse -Force
    }
    Pop-Location
}
