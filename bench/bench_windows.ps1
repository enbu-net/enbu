# Disk benchmark for GitHub-hosted Windows runners (temporary bench branch).
$ErrorActionPreference = 'Continue'
$summary = $env:GITHUB_STEP_SUMMARY
function Say($s) { Write-Output $s; Add-Content -Path $summary -Value $s }

Say "## $env:ImageOS $env:ImageVersion ($env:RUNNER_ARCH)"
Say '```'
try {
  $imds = Invoke-RestMethod -Headers @{ Metadata = 'true' } -TimeoutSec 5 `
    'http://169.254.169.254/metadata/instance/compute?api-version=2021-02-01'
  Say "vmSize: $($imds.vmSize)  location: $($imds.location)"
  Say "osDisk: $($imds.storageProfile.osDisk | ConvertTo-Json -Depth 5 -Compress)"
  Say "resourceDisk: $($imds.storageProfile.resourceDisk | ConvertTo-Json -Compress)"
  Say "dataDisks: $($imds.storageProfile.dataDisks | ConvertTo-Json -Depth 5 -Compress)"
} catch { Say "IMDS unavailable: $_" }
Say ((Get-CimInstance Win32_ComputerSystem | Select-Object Manufacturer, Model, NumberOfLogicalProcessors, TotalPhysicalMemory | Format-List | Out-String).Trim())
Say ((Get-CimInstance Win32_Processor | Select-Object -First 1 Name | Format-List | Out-String).Trim())
Say ((Get-PhysicalDisk | Format-Table DeviceId, FriendlyName, MediaType, BusType, Size -AutoSize | Out-String).Trim())
Say ((Get-Disk | Format-Table Number, FriendlyName, Model, BusType, PartitionStyle, Size -AutoSize | Out-String).Trim())
Say ((Get-Partition | Where-Object DriveLetter | Format-Table DiskNumber, DriveLetter, Size -AutoSize | Out-String).Trim())
Say ((Get-Volume | Where-Object DriveLetter | Format-Table DriveLetter, FileSystemType, AllocationUnitSize, Size, SizeRemaining -AutoSize | Out-String).Trim())
foreach ($d in 'C:', 'D:') {
  Say "fsutil devdrv query $d : $((fsutil devdrv query $d 2>&1 | Out-String).Trim())"
}
Say "Defender realtime: $((Get-MpComputerStatus -ErrorAction SilentlyContinue).RealTimeProtectionEnabled)"
Say "Defender exclusions: $((Get-MpPreference -ErrorAction SilentlyContinue).ExclusionPath -join ', ')"
Say "Filter drivers:"
Say ((fltmc instances 2>&1 | Out-String).Trim())
Say '```'

# DiskSpd
$tools = Join-Path $env:RUNNER_TEMP 'tools'
New-Item -ItemType Directory -Force $tools | Out-Null
Invoke-WebRequest 'https://github.com/microsoft/diskspd/releases/latest/download/DiskSpd.zip' -OutFile "$tools\diskspd.zip"
Expand-Archive "$tools\diskspd.zip" -DestinationPath "$tools\diskspd" -Force
$arch = if ($env:RUNNER_ARCH -eq 'ARM64') { 'ARM64' } else { 'amd64' }
$diskspd = Get-ChildItem -Recurse "$tools\diskspd" -Filter diskspd.exe | Where-Object { $_.FullName -match "\\$arch\\" } | Select-Object -First 1
Say "diskspd: $($diskspd.FullName)"

$tests = [ordered]@{
  'rand4k-read-qd128' = '-b4K -r -o32 -t4 -w0'
  'rand4k-write-qd1'  = '-b4K -r -o1 -t1 -w100'
  'seq1m-read'        = '-b1M -si -o8 -t1 -w0'
  'seq1m-write'       = '-b1M -si -o8 -t1 -w100'
}
$rows = @()
function Bench-Location($name, $dir) {
  New-Item -ItemType Directory -Force $dir | Out-Null
  $file = Join-Path $dir 'diskspd.dat'
  foreach ($t in $tests.Keys) {
    $argStr = "$($tests[$t]) -d10 -W2 -Sh -L -Z1M -c1G $file"
    $out = & $diskspd.FullName $argStr.Split(' ') 2>&1 | Out-String
    $total = ($out -split "`n" | Where-Object { $_ -match '^\s*total:' } | Select-Object -First 1)
    $f = ($total -replace '^\s*total:', '').Split('|') | ForEach-Object { $_.Trim() }
    $script:rows += [pscustomobject]@{ Location = $name; Test = $t; MiBps = $f[2]; IOPS = $f[3]; AvgLatMs = $f[4] }
  }
  Remove-Item -Force $file -ErrorAction SilentlyContinue
  if (Get-Command python -ErrorAction SilentlyContinue) {
    python "$env:GITHUB_WORKSPACE\disk_bench.py" $dir $name
  }
}

function New-Vhd($hostDrive, $letter, $fs) {
  $path = "${hostDrive}\bench-$fs.vhdx"
  $script = @"
create vdisk file="$path" maximum=4096 type=fixed
select vdisk file="$path"
attach vdisk
create partition primary
assign letter=$letter
"@
  $script | Set-Content "$env:RUNNER_TEMP\dp.txt" -Encoding ascii
  diskpart /s "$env:RUNNER_TEMP\dp.txt" | Out-Null
  $ok = $false
  try { Format-Volume -DriveLetter $letter -FileSystem $fs -Force -Confirm:$false -ErrorAction Stop | Out-Null; $ok = $true }
  catch {
    if ($fs -eq 'ReFS') {
      try { Format-Volume -DriveLetter $letter -DevDrive -Force -Confirm:$false -ErrorAction Stop | Out-Null; $ok = $true; Say "($letter formatted as Dev Drive)" }
      catch { Say "format $fs on $letter failed: $_" }
    } else { Say "format $fs on $letter failed: $_" }
  }
  return $ok
}

Bench-Location 'C: (OS disk)' 'C:\bench'
Bench-Location 'D: (temp disk)' 'D:\bench'

if (Test-Path 'R:\') { Bench-Location 'R: (ImDisk RAM disk, NTFS)' 'R:\bench' }

$vhds = @(@('C:', 'P', 'NTFS'), @('C:', 'Q', 'ReFS'), @('D:', 'S', 'NTFS'), @('D:', 'T', 'ReFS'))
foreach ($v in $vhds) {
  if (New-Vhd $v[0] $v[1] $v[2]) { Bench-Location "VHDX $($v[2]) on $($v[0])" "$($v[1]):\bench" }
}

Say ''
Say '| Location | Test | MiB/s | IOPS | Avg latency (ms) |'
Say '|---|---|---:|---:|---:|'
foreach ($r in $rows) { Say "| $($r.Location) | $($r.Test) | $($r.MiBps) | $($r.IOPS) | $($r.AvgLatMs) |" }
$rows | ConvertTo-Json | Set-Content "$env:RUNNER_TEMP\diskspd.json"
exit 0
