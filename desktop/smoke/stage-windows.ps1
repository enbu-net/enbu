[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$BuiltExe)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

# The Windows release asset is the bare enbu-desktop.exe, so staging copies
# the build out of the source tree, where a download would land.
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or
    -not $env:RUNNER_TEMP -or -not (Test-Path -LiteralPath $env:RUNNER_TEMP -PathType Container)) {
    throw 'Package smoke requires a disposable GitHub-hosted runner'
}
$source = Get-Item -LiteralPath $BuiltExe
if ($source.Name -cne 'enbu-desktop.exe' -or $source.PSIsContainer -or
    ($source.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or $source.Length -eq 0) {
    throw 'Expected the fresh production enbu-desktop.exe, not a link or directory'
}
$stage = Join-Path $env:RUNNER_TEMP 'enbu-gui-stage'
$null = New-Item -ItemType Directory -Path $stage
$app = Join-Path $stage 'enbu-desktop.exe'
try {
    Copy-Item -LiteralPath $source.FullName -Destination $app
    $hash = (Get-FileHash -LiteralPath $source.FullName -Algorithm SHA256).Hash
    if ((Get-FileHash -LiteralPath $app -Algorithm SHA256).Hash -cne $hash) {
        throw 'Staged desktop executable differs from the build'
    }
    Write-Host "Windows CI package: PE SHA256 $hash"
} catch {
    Remove-Item -LiteralPath $stage -Recurse -Force -ErrorAction SilentlyContinue
    throw
}
# The existing unsaved-close step reuses this path until the hosted runner is torn down.
$app
