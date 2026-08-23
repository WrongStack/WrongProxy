# WrongProxy dev launcher: Go backend (go run) + Vite frontend in parallel.
#
#   - Requires no environment file or runtime configuration.
#   - Installs webui dependencies on first run.
#   - Ctrl-C (or either process dying) stops both.
#
# Usage (PowerShell 5.1+ / pwsh 7): .\dev.ps1
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot

# --- preflight ---------------------------------------------------------------
foreach ($tool in 'go', 'node', 'npm') {
  if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) {
    Write-Host "[dev] missing dependency: $tool" -ForegroundColor Red
    exit 1
  }
}
if (-not (Test-Path "$PSScriptRoot\webui\node_modules")) {
  Write-Host '[dev] installing webui dependencies...'
  Push-Location webui
  npm install
  Pop-Location
}

# npm is npm.cmd on Windows; resolve the real path so Start-Process finds it.
$npmCmd = (Get-Command npm).Source

$port = 8000

# Vite proxies /api and /proxy to localhost:8000 (hardcoded), so a busy port
# means the SPA would silently talk to the *other* instance. Fail loudly.
$probe = New-Object System.Net.Sockets.TcpClient
try {
  $iar = $probe.BeginConnect('127.0.0.1', [int]$port, $null, $null)
  if ($iar.AsyncWaitHandle.WaitOne(300) -and $probe.Connected) {
    Write-Host "[dev] port $port is already in use - stop the running WrongProxy first." -ForegroundColor Red
    exit 1
  }
}
finally { $probe.Close() }

Write-Host "[dev] backend  -> http://localhost:$port (go run ./cmd/wrongproxy)"
Write-Host '[dev] frontend -> http://localhost:5173 (Vite, proxies /api + /proxy to the backend)'
Write-Host '[dev] Ctrl-C stops both.'

function Stop-Tree([System.Diagnostics.Process]$p) {
  if (-not $p -or $p.HasExited) { return }
  if ($env:OS -eq 'Windows_NT') {
    # taskkill /T takes down the go run -> binary and npm -> node child trees.
    & taskkill /PID $p.Id /T /F 2>$null | Out-Null
  }
  else {
    # On unix the children share our terminal, so Ctrl-C already reached them.
    $p.Kill()
  }
}

$backend = Start-Process -FilePath 'go' `
  -ArgumentList @('run', './cmd/wrongproxy') -NoNewWindow -PassThru
$frontend = Start-Process -FilePath $npmCmd `
  -ArgumentList @('run', 'dev') -WorkingDirectory "$PSScriptRoot\webui" -NoNewWindow -PassThru

try {
  # Exit as soon as either process dies so finally stops the survivor.
  while (-not $backend.HasExited -and -not $frontend.HasExited) {
    Start-Sleep -Milliseconds 500
  }
}
finally {
  Write-Host '[dev] stopping...'
  Stop-Tree $frontend
  Stop-Tree $backend
}
