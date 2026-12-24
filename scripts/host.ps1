# Desktop build and isolated WebView probes. Keep upstream sources and the module cache unchanged.
param([switch]$Baseline,[switch]$RegressionOnly,[switch]$Desktop,[switch]$Current,[switch]$M87,[switch]$RemotePreview)
if ($RemotePreview -and !$M87){throw "Remote preview requires M87"}
if ($M87 -and (!$Desktop -or !$Current)) {throw "M8.7 requires -Desktop -Current"}
if ($Desktop -and ($Baseline -or $RegressionOnly)) {throw 'Desktop always requires host policies'}
$ErrorActionPreference='Stop'
function Assert-SingleHook([string]$Text,[string]$Needle) {
    if ($Text.Split($Needle,[StringSplitOptions]::None).Length -ne 2) {
        throw "Expected exactly one host hook: $Needle"
    }
}
Push-Location (Split-Path $PSScriptRoot)
try {
    $build = New-Item -ItemType Directory -Force -Path 'build'
    $scratch=$null
    $flags = @('-tags','production','-trimpath','-buildvcs=false')
    $name='YamiVPS-M0.3.exe'
    if ($Baseline) {
        $name='baseline.exe'
    } else {
        $dir = go list -m -f '{{.Dir}}' github.com/wailsapp/wails/v2
        if ($LASTEXITCODE -or !$dir) {throw 'Go module lookup failed'}
        $path = Join-Path $dir 'internal\frontend\desktop\windows\frontend.go'
        if ((Get-FileHash $path).Hash -ne '9598C7F21779E2332DB788A9E09F3B4856D563AB5FC2C93BF7035743B9D7BEFA') {throw 'Unexpected Wails source. Review before adapting.'}
        $source = [IO.File]::ReadAllText($path)
        if ((Get-FileHash 'scripts/host/policy_windows.go').Hash -ne '5577F342A50C4511A62F2F814B662CEED3548E59E0F903C7565C1B2E7B3F9BDD') {
            throw 'Unexpected host policy'
        }
        foreach ($needle in @('chromium.SetGlobalPermission(edge.CoreWebView2PermissionStateAllow)',
            'func (f *Frontend) processRequest(', 'uri, _ := req.GetUri()', 'webviewRequest, err := webview.NewRequest(',
            'import (', 'chromium.Navigate(f.startURL.String())', 'f.chromium.Focus()')) {
            Assert-SingleHook $source $needle
        }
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
        Copy-Item -LiteralPath 'scripts\host\policy_windows.go' -Destination $target
        $replacement=Join-Path $fork 'internal\frontend\desktop\windows\frontend.go'
        (Get-Item $replacement).IsReadOnly=$false
        $patched=$source.Substring(0,$a)+$policy+[char]10+$source.Substring($b)
        $patched=$patched.Replace('import (','import ('+[char]10+'host "github.com/wailsapp/wails/v2/internal/frontend/desktop/windows/m0host"')
        $patched=$patched.Replace('chromium.Navigate(f.startURL.String())','host.Install(chromium,f.startURL.String())'+[char]10+'chromium.Navigate(f.startURL.String())')
        # A modal Windows dialog can return focus before its owner is enabled.
        # Chromium.Focus exits the process on a failed MoveFocus. Use the
        # controller's error-returning API for this presentation-only operation.
        $focus=@"
if ok,_,_:=w.NewLazySystemDLL("user32.dll").NewProc("IsWindowEnabled").Call(uintptr(f.mainWindow.Handle()));ok==0 {
    if len(os.Args)==2&&os.Args[1]=="--check-cancel"{fmt.Println("M0: skipped disabled focus")}
    return
}
if err:=f.chromium.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC);err!=nil {
    fmt.Println("M0: focus unavailable; waiting for the next focus event")
    return
}
if len(os.Args)==2&&os.Args[1]=="--check-cancel"{fmt.Println("M0: enabled focus restored")}
"@
        if (($patched.Split('f.chromium.Focus()').Length -ne 2)) {throw 'Unexpected Wails focus implementation'}
        $patched=$patched.Replace('f.chromium.Focus()',$focus)
        $probe=@"
if len(os.Args)==2 && os.Args[1]=="--check-cancel" && !f.hasStarted {
    fmt.Println("M0: restoring focus on the hidden test window")
    enable:=w.NewLazySystemDLL("user32.dll").NewProc("EnableWindow")
    enable.Call(uintptr(f.mainWindow.Handle()),0)
    f.onFocus(nil)
    enable.Call(uintptr(f.mainWindow.Handle()),1)
    f.onFocus(nil)
    fmt.Println("M0: focus callback returned")
}
"@
        $marker='func (f *Frontend) navigationCompleted(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {'
        Assert-SingleHook $patched $marker
        $patched=$patched.Replace($marker,$marker+[char]10+$probe+[char]10)
        [IO.File]::WriteAllText($replacement, $patched)
        $wnd=Join-Path $fork 'internal\frontend\desktop\windows\window.go'
        if ((Get-FileHash $wnd).Hash -ne '6350F93743864A887C9860528D30895E0B4DC577B18E9E764ACCA2DBA8B05C08') {throw 'Unexpected window implementation'}
        (Get-Item $wnd).IsReadOnly=$false
        $code=[IO.File]::ReadAllText($wnd)
        Assert-SingleHook $code 'case win32.WM_POWERBROADCAST:'
        # A Windows session change only locks the screen (OnResume). Suspend still ends every connection (OnSuspend).
        $code=$code.Replace('case win32.WM_POWERBROADCAST:', 'case 0x02B1: if w.OnResume != nil {w.OnResume()}' + [char]10 + 'case win32.WM_POWERBROADCAST:')
        if ($Desktop) {
            Assert-SingleHook $code 'case 0x02B1:'
            $code=$code.Replace('case 0x02B1:', 'case 0x8039: if wparam==1 && (lparam==0x202 || lparam==0x205) { w.Show(); if w.IsMinimised(){w.Restore()}; w32.SetForegroundWindow(w32.HWND(w.Handle())) }; return 0' + [char]10 + 'case 0x02B1:')
        }
        [IO.File]::WriteAllText($wnd,$code)
        $mod=Join-Path $scratch.FullName 'probe.mod'
        Copy-Item -LiteralPath go.mod -Destination $mod
        Copy-Item -LiteralPath go.sum -Destination (Join-Path $scratch.FullName 'probe.sum')
        # go version -m embeds replacement paths even with -trimpath.
        $replacementPath="./build/$($scratch.Name)/wails"
        go mod edit "-modfile=$mod" "-replace=github.com/wailsapp/wails/v2=$replacementPath"
        if ($LASTEXITCODE) {throw 'Staging failed'}
        $flags += "-modfile=$mod"
        if ($Desktop) { $flags += '-ldflags=-H=windowsgui -s -w -X=main.hardened=1' }
        else { $flags += '-ldflags=-X=main.hardened=1' }
    }
    $binary=Join-Path $build.FullName $name
    if ($RegressionOnly) {
        if ($Baseline){throw 'Regression build requires host policy'}
        $binary=Join-Path $scratch.FullName 'regression.exe'
    }
    if ($Desktop) {
        $version=if ($M87) {'0.9.0.0'} elseif ($Current) {'1.0.0.0'} else {'6.5.1.0'}
        $binary=Join-Path $build.FullName $(if ($RemotePreview) {'YamiVPS-M9.0-Remote.exe'} elseif ($M87) {'YamiVPS-M9.0.exe'} elseif ($Current) {'YamiVPS.exe'} else {'YamiVPS-M6.5.1.exe'})
        $defines=if ($M87) {'/define:CURRENT,PREVIEW87'} elseif ($Current) {'/define:CURRENT'} else {'/define:LEGACY'}
        $compiler=Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
        $stamp=Join-Path $scratch.FullName 'stamp.exe'
        $resources=@()
        if ($Current) { $resources += "/win32icon:$((Resolve-Path 'installer/current/YamiVPS.ico').Path)" }
        & $compiler $defines @resources /nologo /platform:x64 /optimize+ "/out:$stamp" /utf8output /codepage:65001 (Resolve-Path 'installer/Stamp.cs').Path
        if ($LASTEXITCODE) {throw 'Version resource build failed'}
        $object=Join-Path $scratch.FullName 'app.syso'
        & $stamp $object
        if ($LASTEXITCODE) {throw 'Version resource failed'}
        # Keep generated COFF objects out of the source tree and concurrent test builds.
        $appSource=New-Item -ItemType Directory -Path (Join-Path $scratch.FullName 'desktop')
        if ((Test-Path -LiteralPath 'frontend/dist/m87.txt') -ne [bool]$M87) {throw 'Desktop channel does not match frontend'}
        $assets=New-Item -ItemType Directory -Path (Join-Path $appSource.FullName 'web')
        Get-ChildItem -Path 'cmd/yamivps/*.go' -File -Exclude '*_test.go' | Copy-Item -Destination $appSource.FullName
        Copy-Item -LiteralPath 'cmd/yamivps/scripts' -Destination $appSource.FullName -Recurse
        Copy-Item -LiteralPath 'frontend/dist' -Destination $assets.FullName -Recurse
        Copy-Item -LiteralPath $object -Destination $appSource.FullName
        if ($flags -cnotcontains '-ldflags=-H=windowsgui -s -w -X=main.hardened=1') { throw 'Missing desktop policy flag' }
        if ($M87) { $flags[-1]+=' -X=main.currentChannel=87' } elseif ($Current) { $flags[-1]+=' -X=main.currentChannel=1' }
        if ($RemotePreview) { $flags[-1]+=' -X=main.remoteBuild=1' }
        go build @flags -o $binary "./build/$($scratch.Name)/desktop"
        if ($LASTEXITCODE) {throw 'Desktop build failed'}
        $metadata=go version -m $binary | Select-Object -Skip 1
        if($LASTEXITCODE -or !$metadata -or $metadata -match '(?i)[a-z]:[\\/]'){throw 'Unexpected desktop build metadata'}
        $info=(Get-Item -LiteralPath $binary).VersionInfo
        if($info.ProductName -ne 'YamiVPS' -or $info.FileVersion -ne $version){throw 'Invalid version resource'}
        $smokeMode=if ($RemotePreview) {'--smoke-m87-remote'} elseif ($M87) {'--smoke-m87'} else {'--smoke'}
        & $binary $smokeMode | Out-Null
        if ($LASTEXITCODE) {throw 'Desktop locked-window smoke failed'}
        Get-FileHash $binary | Format-List Hash,Path
        return
    }
    go build @flags -o $binary ./tests/window
    if ($LASTEXITCODE) {throw 'Probe build failed'}
    Get-FileHash $binary | Format-List Hash,Path
    & $binary --smoke
    if ($LASTEXITCODE) {throw 'Smoke failed'}
    $cancelTrace = & $binary --check-cancel
    $cancelTrace
    if ($LASTEXITCODE -or !($cancelTrace -match '^M0: two simulated cancels')) {throw 'Cancel regression failed'}
    if (!$Baseline -and (!($cancelTrace -match '^M0: skipped disabled focus') -or !($cancelTrace -match '^M0: enabled focus restored'))) {throw 'Focus recovery was not verified'}
    if (!$Baseline) {
        & $binary --check-session
        if ($LASTEXITCODE) {throw 'Session notification test failed'}
        $audit=& $binary --check-isolation
        $audit
        if ($LASTEXITCODE -or !($audit -match '^M0 host: popup blocked') -or !($audit -match '^M0 host: download cancelled') -or !($audit -match '^M0 host: (protocol|navigation) cancelled') -or !($audit -match '^M0: frame, script, connect blocked')) {throw 'WebView isolation test failed'}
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
