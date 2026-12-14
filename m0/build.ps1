# M0 experimental build. Keep upstream sources and the module cache unchanged.
param([switch]$Baseline)
$ErrorActionPreference='Stop'
Push-Location (Split-Path $PSScriptRoot)
try {
    $build = New-Item -ItemType Directory -Force -Path 'build'
    $scratch=$null
    $flags = @('-tags','production','-trimpath','-buildvcs=false')
    $name='YamiVPS-M0.2.exe'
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
        $target=Join-Path $fork 'internal\frontend\desktop\windows\m0host'
        New-Item -Type Directory -Path $target | Out-Null
        Copy-Item -LiteralPath 'm0\host\policy_windows.go' -Destination $target
        $replacement=Join-Path $fork 'internal\frontend\desktop\windows\frontend.go'
        (Get-Item $replacement).IsReadOnly=$false
        $patched=$source.Substring(0,$a)+$policy+[char]10+$source.Substring($b)
        $patched=$patched.Replace('import (','import ('+[char]10+'host "github.com/wailsapp/wails/v2/internal/frontend/desktop/windows/m0host"')
        $patched=$patched.Replace('chromium.Navigate(f.startURL.String())','host.Install(chromium,f.startURL.String())'+[char]10+'chromium.Navigate(f.startURL.String())')
        [IO.File]::WriteAllText($replacement, $patched)
        $wnd=Join-Path $fork 'internal\frontend\desktop\windows\window.go'
        if ((Get-FileHash $wnd).Hash -ne '6350F93743864A887C9860528D30895E0B4DC577B18E9E764ACCA2DBA8B05C08') {throw 'Unexpected window implementation'}
        (Get-Item $wnd).IsReadOnly=$false
        $code=[IO.File]::ReadAllText($wnd).Replace('case win32.WM_POWERBROADCAST:', 'case 0x02B1: if w.OnSuspend != nil {w.OnSuspend()}' + [char]10 + 'case win32.WM_POWERBROADCAST:')
        [IO.File]::WriteAllText($wnd,$code)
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
    & $binary --check-cancel
    if ($LASTEXITCODE) {throw 'Cancel regression failed'}
    if (!$Baseline) {
        & $binary --check-session
        if ($LASTEXITCODE) {throw 'Session notification test failed'}
    }
    $trace = & $binary --check-navigation
    if ($LASTEXITCODE) {throw 'Check failed'}
    $trace
    if ($Baseline) {
        if (!($trace -match '^BLOCK M1:')) {throw 'Baseline behavior changed'}
    } elseif (($trace -match '^BLOCK M1:') -or !($trace -match '^M0 host: navigation cancelled') -or !($trace -match '^M0: original window active')) {
        throw 'Host policy regression or inconclusive result'
    }
} finally {
    if ($scratch -and $scratch.Parent.FullName -eq $build.FullName -and $scratch.Name -match '^[0-9a-f]{32}$') {
        Remove-Item -LiteralPath $scratch.FullName -Recurse -Force
    }
    Pop-Location
}
