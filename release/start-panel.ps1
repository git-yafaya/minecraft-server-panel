param([string]$Game)
$ErrorActionPreference = 'Stop'
$binary = Join-Path $PSScriptRoot 'mc-panel.exe'
$settings = Join-Path $env:LOCALAPPDATA 'MC Server Panel'
$current = Join-Path $settings 'current.txt'
if (-not $Game -and (Test-Path -LiteralPath $current)) {
  $saved = [IO.File]::ReadAllText($current)
  if (Test-Path -LiteralPath $saved -PathType Container) { $Game = $saved }
}
if (-not $Game) {
  Add-Type -AssemblyName System.Windows.Forms
  $dialog = New-Object System.Windows.Forms.FolderBrowserDialog
  $dialog.Description = '请选择 Minecraft 服务端根目录'
  $dialog.ShowNewFolderButton = $false
  if ($dialog.ShowDialog() -ne 'OK') { exit 0 }
  $Game = $dialog.SelectedPath
  $dialog.Dispose()
}
$Game = (Get-Item -LiteralPath $Game).FullName
& $binary -setup -game $Game
if ($LASTEXITCODE) { exit $LASTEXITCODE }
[IO.Directory]::CreateDirectory($settings) | Out-Null
[IO.File]::WriteAllText($current, $Game)
$port = if ($env:MC_PANEL_PORT) { $env:MC_PANEL_PORT } else { '8765' }
$flags = @('-game', $Game, '-port', $port)
if ($env:MC_PANEL_NO_OPEN -ne '1') { $flags += '-open' }
& $binary @flags
exit $LASTEXITCODE
