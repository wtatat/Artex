$ErrorActionPreference = 'Stop'
$taskRoot = $PSScriptRoot
$taskTools = Join-Path $taskRoot 'tools\windows-mcp'
$taskPython = Join-Path $taskTools '.venv\Scripts\python.exe'
$taskUv = Get-Command uv -ErrorAction SilentlyContinue
if (-not $taskUv) {
    throw 'uv is required. Install uv from https://docs.astral.sh/uv/getting-started/installation/'
}
& $taskUv.Source venv --python 3.14 --allow-existing (Join-Path $taskTools '.venv')
if ($LASTEXITCODE -ne 0) { throw 'Could not create the computer-use Python environment.' }
$taskLock = Join-Path $taskTools 'requirements.lock'
if (Test-Path -LiteralPath $taskLock) {
    & $taskUv.Source pip sync --python $taskPython $taskLock
} else {
    & $taskUv.Source pip install --python $taskPython 'windows-mcp==0.8.8' 'psycopg[binary]>=3.2,<4'
}
if ($LASTEXITCODE -ne 0) { throw 'Could not install Windows-MCP.' }
& $taskPython (Join-Path $taskTools 'configure.py')
if ($LASTEXITCODE -ne 0) { throw 'MCP registration failed. Start PostgreSQL using ARTEX start.bat and rerun this script.' }
Write-Host 'Windows computer-use is connected. Start a new ARTEX agent run to use it.'
