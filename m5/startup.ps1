# Local smoke only. The desktop uses a temporary profile and exits on locked-ready.
param([ValidateRange(1,50)][int]$Count=30)
$ErrorActionPreference='Stop'
$exe=(Resolve-Path (Join-Path $PSScriptRoot '..\build\YamiVPS-M6.5.1.exe')).Path
$hash=(Get-FileHash -LiteralPath $exe).Hash
$rows=foreach($i in 1..$Count){
    $watch=[Diagnostics.Stopwatch]::StartNew()
    $child=Start-Process -FilePath $exe -ArgumentList '--smoke' -WindowStyle Hidden -PassThru
    $peak=0L
    $handles=0
    try {
        while(!$child.WaitForExit(50)){
            if($watch.Elapsed.TotalSeconds -gt 25){throw 'Isolated smoke timed out'}
            $child.Refresh()
            if(!$child.HasExited){
                try {
                    $peak=[Math]::Max($peak,$child.PeakWorkingSet64)
                    $handles=[Math]::Max($handles,$child.HandleCount)
                } catch { if(!$child.HasExited){throw} }
            }
        }
        $watch.Stop()
        if($child.ExitCode -ne 0){throw 'Locked startup failed'}
        [pscustomobject]@{Run=$i;ElapsedMs=$watch.ElapsedMilliseconds;ParentPeakBytes=$peak;ParentHandles=$handles}
    } finally { $child.Dispose() }
}
if((Get-FileHash -LiteralPath $exe).Hash -ne $hash){throw 'Build changed during smoke test'}
$rows | Export-Csv -LiteralPath (Join-Path (Split-Path $exe) 'M6.5.1-startup.csv')
$sorted=@($rows.ElapsedMs|Sort-Object)
[pscustomobject]@{
    Runs=$Count
    P95ms=$sorted[[Math]::Ceiling($Count*0.95)-1]
    MaxMs=$sorted[-1]
    PeakParentMiB=[Math]::Round(($rows.ParentPeakBytes|Measure-Object -Maximum).Maximum/1MB,1)
    PeakParentHandles=($rows.ParentHandles|Measure-Object -Maximum).Maximum
}
