# Lists the tracked files that one pipeline action builds from. Paths are relative to the root.
[CmdletBinding()]
param([Parameter(Mandatory)][ValidateSet('test','build','package','current','preview')][string]$Action)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$uiTests = @(if ($Action -eq 'preview') { 'tests/management-ui.cjs','tests/connection-ui.cjs','tests/balanced-ui.cjs' } else { 'tests/ui-test.cjs' })
git ls-files -- go.mod go.sum frontend cmd internal scripts installer @uiTests
if ($Action -in 'current','preview') { git ls-files -- LICENSE NOTICE 'licenses/*.txt' }
