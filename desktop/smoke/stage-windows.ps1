[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$BuiltExe)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted' -or
    -not $env:RUNNER_TEMP -or -not (Test-Path -LiteralPath $env:RUNNER_TEMP -PathType Container)) {
    throw 'Package smoke requires a disposable GitHub-hosted runner'
}
$source = Get-Item -LiteralPath $BuiltExe
if ($source.Name -cne 'enbu-desktop.exe' -or $source.PSIsContainer -or
    ($source.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0 -or $source.Length -eq 0) {
    throw 'Expected the fresh production enbu-desktop.exe, not a link or directory'
}
Add-Type -AssemblyName System.IO.Compression.FileSystem
$clock = [Diagnostics.Stopwatch]::StartNew()
$stage = Join-Path $env:RUNNER_TEMP 'enbu-gui-stage'
$scratch = Join-Path $env:RUNNER_TEMP ('enbu-zip-smoke-' + [Guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $scratch
$epoch = $env:SOURCE_DATE_EPOCH
$stageCreated = $false
$failure = $null
try {
    $inputDir = Join-Path $scratch input
    $null = New-Item -ItemType Directory -Path $inputDir
    Copy-Item -LiteralPath $source.FullName -Destination (Join-Path $inputDir 'enbu-desktop.exe')
    $sourceHash = (Get-FileHash -LiteralPath $source.FullName -Algorithm SHA256).Hash
    $archive = Join-Path $scratch 'enbu-desktop.zip'
    $env:SOURCE_DATE_EPOCH = & git log -1 --format=%ct
    if ($LASTEXITCODE -ne 0 -or $env:SOURCE_DATE_EPOCH -notmatch '\A[0-9]+\z') {
        throw 'Could not obtain the checked-out commit timestamp'
    }
    # The successful output stream is only the path consumed by the driver.
    & go run -mod=readonly ./tools/reproarchive zip $archive $inputDir | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Release ZIP codec failed' }
    $zipHash = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash
    $zip = [IO.Compression.ZipFile]::OpenRead($archive)
    try {
        if ($zip.Entries.Count -ne 1) { throw 'Unexpected desktop ZIP entry count' }
        $entry = $zip.Entries[0]
        # The release codec writes Unix file types; also refuse DOS directory/reparse flags.
        if ($entry.FullName -cne 'enbu-desktop.exe' -or $entry.Length -ne $source.Length -or
            (($entry.ExternalAttributes -shr 16) -band 0xf000) -ne 0x8000 -or
            ($entry.ExternalAttributes -band 0x410) -ne 0) {
            throw 'Unexpected desktop ZIP entry path, length, or file type'
        }
        $null = New-Item -ItemType Directory -Path $stage
        $stageCreated = $true
        $app = Join-Path $stage 'enbu-desktop.exe'
        [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $app, $false)
    } finally {
        $zip.Dispose()
    }
    if ((Get-FileHash -LiteralPath $app -Algorithm SHA256).Hash -cne $sourceHash) {
        throw 'Extracted desktop executable differs from the build'
    }
    Write-Host "Windows CI package: ZIP SHA256 $zipHash; PE SHA256 $sourceHash ($($clock.ElapsedMilliseconds) ms)"
} catch {
    $failure = $_
} finally {
    $env:SOURCE_DATE_EPOCH = $epoch
    try {
        Remove-Item -LiteralPath $scratch -Recurse -Force
    } catch {
        if ($null -eq $failure) { $failure = $_ } else { Write-Warning 'Could not remove owned ZIP scratch' }
    }
    if ($null -ne $failure -and $stageCreated) {
        try { Remove-Item -LiteralPath $stage -Recurse -Force }
        catch { Write-Warning 'Could not remove owned failed ZIP stage' }
    }
}
if ($null -ne $failure) { throw $failure }
# The existing unsaved-close step reuses this path until the hosted runner is torn down.
$app
