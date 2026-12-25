# Rejects build inputs outside the reviewed list. Keep the list separate from inputs.ps1:
# one chooses the files, the other states what may be chosen.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('test','build','package','current','preview')][string]$Action,
    [Parameter(Mandatory)][string[]]$Path
)
$ErrorActionPreference = 'Stop'
$allowed = 'go\.(mod|sum)|(cmd|frontend|installer|internal|scripts)/[a-zA-Z0-9_./-]+'
$allowed += if ($Action -eq 'preview') { '|tests/(management-ui|connection-ui|balanced-ui)\.cjs' } else { '|tests/ui-test\.cjs' }
if ($Action -in 'current','preview') {
    $allowed += '|LICENSE|NOTICE|licenses/(go-common-file-dialog-MIT|typescriptify-Apache-2\.0|webviewloader-ISC|winc-MIT)\.txt'
}
foreach ($file in $Path) {
    if ($file -match '(^|/)\.{1,2}(/|\z)') { throw "Input path has a . or .. segment: $file" }
    if ($file -cnotmatch "\A($allowed)\z") { throw "Input not allowed for ${Action}: $file" }
}
