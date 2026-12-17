#Requires -Version 7.3
[CmdletBinding()]
param([switch]$Offline, [switch]$UI)
$ErrorActionPreference = 'Stop'
& "$PSScriptRoot/pipeline.ps1" -Action package @PSBoundParameters
