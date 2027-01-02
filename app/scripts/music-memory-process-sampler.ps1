param(
  [Parameter(Mandatory=$true)][int]$RootPid,
  [int]$DurationSeconds = 600,
  [int]$IntervalSeconds = 5,
  [Parameter(Mandatory=$true)][string]$OutputPath
)
$ErrorActionPreference = 'Stop'
$directory = Split-Path -Parent $OutputPath
New-Item -ItemType Directory -Force -Path $directory | Out-Null
if (Test-Path $OutputPath) { Remove-Item -Force $OutputPath }
$deadline = (Get-Date).AddSeconds($DurationSeconds)
$header = 'timestamp_utc,root_pid,pid,parent_pid,process_name,is_webview2_renderer,working_set_bytes,private_bytes,command_line'
[System.IO.File]::WriteAllText($OutputPath, $header + [Environment]::NewLine, [System.Text.UTF8Encoding]::new($false))
while ((Get-Date) -lt $deadline) {
  $stamp = [DateTime]::UtcNow.ToString('o')
  $all = @(Get-CimInstance Win32_Process)
  $owned = [System.Collections.Generic.HashSet[int]]::new()
  [void]$owned.Add($RootPid)
  $changed = $true
  while ($changed) {
    $changed = $false
    foreach ($item in $all) {
      $parent = [int]$item.ParentProcessId
      $pidValue = [int]$item.ProcessId
      if ($owned.Contains($parent) -and !$owned.Contains($pidValue)) {
        [void]$owned.Add($pidValue)
        $changed = $true
      }
    }
  }
  $lines = [System.Collections.Generic.List[string]]::new()
  foreach ($item in $all) {
    $pidValue = [int]$item.ProcessId
    if (!$owned.Contains($pidValue)) { continue }
    try {
      $process = [System.Diagnostics.Process]::GetProcessById($pidValue)
      try {
        $workingSet = [int64]$process.WorkingSet64
        $privateBytes = [int64]$process.PrivateMemorySize64
      } finally { $process.Dispose() }
      $renderer = ($item.Name -ieq 'msedgewebview2.exe' -and [string]$item.CommandLine -match '--type=renderer')
      $command = ([string]$item.CommandLine).Replace('"','""')
      $line = '"{0}",{1},{2},{3},"{4}",{5},{6},{7},"{8}"' -f $stamp,$RootPid,$pidValue,[int]$item.ParentProcessId,$item.Name,$renderer,$workingSet,$privateBytes,$command
      $lines.Add($line)
    } catch { }
  }
  if ($lines.Count -gt 0) {
    [System.IO.File]::AppendAllText($OutputPath, ($lines -join [Environment]::NewLine) + [Environment]::NewLine, [System.Text.UTF8Encoding]::new($false))
  }
  Start-Sleep -Seconds $IntervalSeconds
}
