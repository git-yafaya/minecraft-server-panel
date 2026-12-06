param([string]$Game)
$ErrorActionPreference = 'Stop'
$binary = Join-Path $PSScriptRoot 'mc-panel.exe'
$port = if ($env:MC_PANEL_PORT) { $env:MC_PANEL_PORT } else { '8765' }
$flags = @('-manage', '-port', $port)
if ($Game) { $flags += @('-game', $Game) }
if ($env:MC_PANEL_NO_OPEN -ne '1') { $flags += '-open' }
& $binary @flags
exit $LASTEXITCODE
