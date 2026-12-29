# Author: DawsonLin
# Purpose: Run the connector Node in the background on Windows.
#
# The Node is a console program. Started by hand it owns a console window, and it
# dies when that window is closed or the session ends. This script registers the
# same executable with the Windows Task Scheduler so it runs with no window,
# survives logout and reboot, and comes back after a crash.
#
# Why the Task Scheduler and not a service
#
# A Windows service is the shape an operator expects, and it is the wrong shape
# for this binary. The Service Control Manager waits for the service process to
# call StartServiceCtrlDispatcher; a console program that never calls it fails to
# start and the error is "service did not start in a timely fashion", which says
# nothing about the real cause. Making the binary a service would mean a new
# build mode, a platform-specific dependency, and a process with no console: the
# interactive console is the only way to change the address or revoke a caller on
# a stateless Node, so a service would take that control surface away.
#
# A wrapper such as NSSM or WinSW solves the dispatcher problem, but it is a
# third-party binary this repository does not ship and does not sign.
#
# The Task Scheduler needs nothing installed, runs the program with no window in
# session 0, restarts it on failure, and starts it at boot. That is the whole
# requirement, so that is what this script does.
#
# Why the action is a generated .cmd and not the executable itself
#
# The Task Scheduler cannot redirect a task's output: stdout and stderr of the
# process it starts go nowhere. The Node writes every log line to stderr and
# writes no log file of its own, so without a redirect there is no record at all.
# A .cmd launcher is the proven way to capture it, and it is generated here
# rather than shipped, because it holds the absolute paths of this machine.
#
# Usage
#
#   powershell -ExecutionPolicy Bypass -File run-node-background.ps1 -Action install -Executable C:\connector\connector-node.exe
#   powershell -ExecutionPolicy Bypass -File run-node-background.ps1 -Action status
#   powershell -ExecutionPolicy Bypass -File run-node-background.ps1 -Action stop
#   powershell -ExecutionPolicy Bypass -File run-node-background.ps1 -Action uninstall
#
# install, uninstall and the generated launcher need an elevated session. status,
# start, stop and rotate do not, except that stopping a task owned by another
# account does.

[CmdletBinding()]
param(
    # install, uninstall, status, start, stop, restart or rotate. rotate is what
    # the generated launcher calls before every start; it is public because an
    # operator may want to bound a long-running log by hand.
    [ValidateSet('install', 'uninstall', 'status', 'start', 'stop', 'restart', 'rotate')]
    [string]$Action = 'status',

    # The Node executable. Required for install, and for the actions that need to
    # know which process is the Node when the state file is gone.
    [string]$Executable,

    # The registered task name. It is a user-facing name, so it uses hyphens.
    [string]$TaskName = 'TopsailAI-Connector-Node',

    # Where the log and the generated launcher live. The default is a logs folder
    # beside the executable, because that folder is the one the person who put the
    # executable there can write to. A folder under Program Files is not writable
    # by a standard user, so pass -LogDir explicitly in that case.
    [string]$LogDir,

    # The account the task runs as. CurrentUser runs as the account that installed
    # it, without storing a password, and sees the files that account can read.
    # System runs as the local machine account, which reads every file on the
    # machine and is a wider grant than the installer intended.
    [ValidateSet('CurrentUser', 'System')]
    [string]$RunAs = 'CurrentUser',

    # Log bounds. The log is rolled over at every start and old logs are pruned at
    # every start, so the total stays bounded across restarts. One long run still
    # writes one file that grows for as long as that run lasts, because the binary
    # does not rotate its own log; -Action rotate bounds it by hand.
    [int]$MaxLogSizeMB = 100,
    [int]$MaxLogBackups = 10,
    [int]$MaxLogAgeDays = 30,

    # uninstall only: also delete the log folder. Off by default, because a log is
    # the only record of why a Node stopped.
    [switch]$RemoveLogs
)

$ErrorActionPreference = 'Stop'

$ScriptPath = $PSCommandPath
$LogFileName = 'connector-node.log'
$LauncherName = 'run-node-background.cmd'

# The record of which executable this installation runs lives in one fixed place
# per machine, so an action that names neither -Executable nor -LogDir can still
# find the installation. A record beside the executable would be a record the
# caller has to know the path of to find, which is the same problem it solves.
$StateDir = Join-Path $env:ProgramData 'topsailai-connector'
$StateFileName = 'node-executable.txt'

function Fail([string]$Message) {
    Write-Error "run-node-background: $Message"
    exit 1
}

function Write-Log([string]$Message) {
    Write-Host "run-node-background: $Message"
}

# Test-Administrator reports whether this session may register a task.
#
# The check is made here rather than left to Register-ScheduledTask, because the
# failure from the cmdlet is an access-denied HRESULT that does not name the
# missing privilege. An operator who sees "A specified logon session does not
# exist" has no way to conclude that they need an elevated prompt.
function Test-Administrator {
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = New-Object Security.Principal.WindowsPrincipal($identity)
    return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

# Get-RecordedExecutable returns the executable path recorded at install time.
function Get-RecordedExecutable {
    $state = Join-Path $StateDir $StateFileName
    if (-not (Test-Path -LiteralPath $state)) { return $null }
    # -Encoding UTF8 matches the write side. Windows PowerShell 5.1 reads a file as
    # the ANSI codepage by default, so a path with a character outside ASCII would
    # come back as a different path and every later action would look for a file
    # that does not exist.
    $value = (Get-Content -LiteralPath $state -Raw -Encoding UTF8).Trim()
    if (-not $value) { return $null }
    return $value
}

# Resolve-LogDir decides where the log and the launcher go.
#
# The order is: an explicit -LogDir, then the folder beside the recorded
# executable, then the folder beside -Executable. The recorded path comes before
# -Executable so that `status` and `stop` find the installation the task was
# registered for, even when the caller names a different copy.
function Resolve-LogDir {
    if ($LogDir) { return $LogDir }

    $exe = Get-RecordedExecutable
    if (-not $exe) { $exe = $Executable }
    if (-not $exe) { return $null }
    return (Join-Path (Split-Path -Parent $exe) 'logs')
}

# Resolve-Executable returns the executable this installation runs.
#
# The recorded path is preferred over -Executable, because the actions that
# inspect or stop the Node must act on the process this task started. Matching by
# process name alone is not enough: a host may run another copy of the same
# executable, and stopping by name would stop a process this task never started.
function Resolve-Executable {
    $recorded = Get-RecordedExecutable
    if ($recorded) { return $recorded }
    if ($Executable) { return $Executable }
    return $null
}

# Invoke-LogRotate rolls the current log over when it reached the size bound.
#
# The rollover happens before the Node starts, which is the only moment at which
# the file is safe to rename: while the Node runs it holds the file open, and
# Windows refuses to rename a file another process has open. That is also why the
# rotation cannot run while the Node is up, and why one long run is not bounded by
# this script alone.
function Invoke-LogRotate {
    param([string]$Directory)

    if (-not (Test-Path -LiteralPath $Directory)) { return }

    $current = Join-Path $Directory $LogFileName
    if (-not (Test-Path -LiteralPath $current)) { return }

    $size = (Get-Item -LiteralPath $current).Length
    if ($size -lt ($MaxLogSizeMB * 1MB)) { return }

    $stamp = Get-Date -Format 'yyyyMMddHHmmss'
    $archived = Join-Path $Directory "connector-node-$stamp.log"
    Move-Item -LiteralPath $current -Destination $archived -Force
    Write-Log "rotate: $current reached $([math]::Round($size / 1MB)) MB; archived as $archived"
}

# Invoke-LogPrune removes archived logs past the count bound or the age bound.
#
# Both bounds exist because they fail differently. The count bound stops a Node
# that restarts often from filling the disk with small files; the age bound stops
# a Node that restarts rarely from keeping a year of logs. Every removal is
# printed, because a log that disappears without a word reads as a lost record.
function Invoke-LogPrune {
    param([string]$Directory)

    if (-not (Test-Path -LiteralPath $Directory)) { return }

    $archived = @(Get-ChildItem -LiteralPath $Directory -Filter 'connector-node-*.log' -File -ErrorAction SilentlyContinue |
        Sort-Object -Property LastWriteTime -Descending)
    if ($archived.Count -eq 0) { return }

    $cutoff = (Get-Date).AddDays(-1 * $MaxLogAgeDays)

    # The two bounds are collected into one list before anything is removed.
    # Filtering while iterating over the same collection would drop entries whose
    # position shifted, and a log that survives a prune it should have failed is a
    # log the operator believes was deleted.
    $victims = @{}
    foreach ($file in @($archived | Select-Object -Skip $MaxLogBackups)) { $victims[$file.FullName] = $file }
    foreach ($file in @($archived | Where-Object { $_.LastWriteTime -lt $cutoff })) { $victims[$file.FullName] = $file }

    foreach ($file in $victims.Values) {
        Write-Log "prune: removed $($file.FullName)"
        Remove-Item -LiteralPath $file.FullName -Force
    }
}

# Invoke-LogMaintenance is the rotate-then-prune pair the launcher calls.
function Invoke-LogMaintenance {
    param([string]$Directory)
    Invoke-LogRotate -Directory $Directory
    Invoke-LogPrune -Directory $Directory
}

# Get-NodeProcess returns the processes that run exactly this executable.
#
# The comparison is on the full executable path and it is case-insensitive,
# because Windows paths are. A name-only match would answer "some process called
# connector-node.exe is running", which is not the question: the question is
# whether the process this task started is running.
function Get-NodeProcess {
    param([string]$Path)

    if (-not $Path) { return @() }

    # The filter is built from the file name only, and the full path is compared
    # afterwards. A WQL string literal cannot carry a backslash reliably, so
    # putting the whole path in the filter is a filter that silently matches
    # nothing, and a status that reports "not running" for a Node that is running
    # is worse than no status at all.
    $name = [System.IO.Path]::GetFileName($Path)
    $found = @(Get-CimInstance -ClassName Win32_Process -Filter "Name='$name'" -ErrorAction SilentlyContinue |
        Where-Object {
            if ($_.ExecutablePath) { return ($_.ExecutablePath -ieq $Path) }
            # A process owned by another account can hide its executable path from
            # a non-elevated query while still reporting its command line. Falling
            # back to the command line keeps `status` honest for a task installed
            # with -RunAs System; without the fallback it would report "not
            # running" for a Node that is serving.
            return ($_.CommandLine -and ($_.CommandLine -imatch [regex]::Escape($Path)))
        })
    return $found
}

# Write-Launcher generates the .cmd the task runs.
#
# The redirect is inside the launcher rather than in the task action, because the
# task action is one command line with no shell and no redirection. The launcher
# calls back into this script for the log maintenance, so the bounds live in one
# place instead of being repeated in a generated file nobody reads.
function Write-Launcher {
    param([string]$Directory, [string]$Exe, [string]$Log)

    $launcher = Join-Path $Directory $LauncherName

    # The rotate call is best-effort on purpose. A log folder that cannot be
    # written must not stop the Node from starting, because a Node that is not
    # running serves nothing while a Node with no log serves everything. The
    # failure is therefore swallowed here and the Node's own output still lands in
    # the log, where the next read shows what happened.
    $rotate = "powershell -NoProfile -ExecutionPolicy Bypass -File `"$ScriptPath`" -Action rotate -LogDir `"$Directory`" -MaxLogSizeMB $MaxLogSizeMB -MaxLogBackups $MaxLogBackups -MaxLogAgeDays $MaxLogAgeDays >nul 2>&1"

    $lines = @(
        '@echo off',
        'rem Generated by run-node-background.ps1. Do not edit; re-run install to regenerate it.',
        $rotate,
        "`"$Exe`" run >> `"$Log`" 2>&1"
    )
    # OEM is the codepage cmd.exe reads a batch file in, so a path with a character
    # outside ASCII survives the round trip. ASCII would replace it with '?' and the
    # launcher would name a file that does not exist.
    Set-Content -LiteralPath $launcher -Value $lines -Encoding OEM
    return $launcher
}

# Get-Task returns the registered task, or $null.
function Get-Task {
    return (Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue)
}

# Install registers the task and starts it once.
function Install-Node {
    if (-not (Test-Administrator)) {
        Fail "install needs an elevated session; open PowerShell as Administrator and run it again"
    }
    if (-not $Executable) { Fail "-Executable is required for install; name the connector-node.exe path" }
    if (-not (Test-Path -LiteralPath $Executable -PathType Leaf)) { Fail "$Executable does not exist" }
    if ($MaxLogSizeMB -lt 1 -or $MaxLogBackups -lt 1 -or $MaxLogAgeDays -lt 1) {
        Fail "-MaxLogSizeMB, -MaxLogBackups and -MaxLogAgeDays must all be at least 1"
    }

    $Executable = (Resolve-Path -LiteralPath $Executable).Path

    # The folder is derived from the executable named on this command line, not
    # from the recorded one: a reinstall that moves the executable must put the
    # log beside the new copy, and Resolve-LogDir prefers the old record.
    if ($LogDir) { $Directory = $LogDir } else { $Directory = Join-Path (Split-Path -Parent $Executable) 'logs' }
    if (-not (Test-Path -LiteralPath $Directory)) {
        New-Item -ItemType Directory -Path $Directory -Force | Out-Null
        Write-Log "created $Directory"
    }

    # A log folder that cannot be written is refused here rather than discovered
    # later as a Node that runs and records nothing. The test is a real write, not
    # an attribute check, because a read-only attribute and a denied ACL are two
    # different failures and only one of them shows up in the attribute.
    $probe = Join-Path $Directory 'write-probe.tmp'
    try {
        Set-Content -LiteralPath $probe -Value 'probe' -Encoding ascii -ErrorAction Stop
    } catch {
        Fail "$Directory is not writable by this session; pass -LogDir to name a folder that is"
    }
    Remove-Item -LiteralPath $probe -Force

    $log = Join-Path $Directory $LogFileName
    $launcher = Write-Launcher -Directory $Directory -Exe $Executable -Log $log

    # The record is written where every later action reads it, and it is written
    # before the task is registered so a registration that fails leaves a record
    # that names the executable the operator tried.
    if (-not (Test-Path -LiteralPath $StateDir)) {
        New-Item -ItemType Directory -Path $StateDir -Force | Out-Null
    }
    # UTF8 rather than ASCII, because the path may hold a character outside ASCII
    # and an ASCII write would replace it with '?' and record a path that does not
    # exist. The read side names the same encoding, because Windows PowerShell 5.1
    # reads a file as the ANSI codepage unless told otherwise.
    Set-Content -LiteralPath (Join-Path $StateDir $StateFileName) -Value $Executable -Encoding UTF8

    # AtStartup rather than AtLogOn, because the requirement is that the Node is
    # there after a reboot whether or not anybody logs on. A task that starts at
    # logon is a Node that is absent until a human types a password.
    $trigger = New-ScheduledTaskTrigger -AtStartup

    if ($RunAs -eq 'System') {
        $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    } else {
        # S4U runs the task with this account's token without storing a password,
        # and without an interactive session. The cost is that the process has no
        # network credentials, which does not matter here: the Node makes one
        # outbound connection and reads local files.
        $principal = New-ScheduledTaskPrincipal -UserId "$env:USERDOMAIN\$env:USERNAME" -LogonType S4U -RunLevel Limited
    }

    $settings = New-ScheduledTaskSettingsSet `
        -AllowStartIfOnBatteries `
        -DontStopIfGoingOnBatteries `
        -StartWhenAvailable `
        -MultipleInstances IgnoreNew `
        -RestartCount 3 `
        -RestartInterval (New-TimeSpan -Minutes 1) `
        -ExecutionTimeLimit ([TimeSpan]::Zero)

    # ExecutionTimeLimit is zero, which means no limit. The default is 72 hours,
    # and a task that is stopped after three days is a Node that disappears on a
    # schedule nobody chose.

    $action = New-ScheduledTaskAction -Execute "$env:SystemRoot\System32\cmd.exe" `
        -Argument "/c `"$launcher`"" `
        -WorkingDirectory (Split-Path -Parent $Executable)

    Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger `
        -Principal $principal -Settings $settings `
        -Description "Runs the TopsailAI Connector Node in the background. Managed by run-node-background.ps1." `
        -Force | Out-Null

    Write-Log "registered task $TaskName as $RunAs"
    Write-Log "executable $Executable"
    Write-Log "launcher   $launcher"
    Write-Log "log        $log"

    Start-ScheduledTask -TaskName $TaskName
    Start-Sleep -Seconds 3
    Show-Status
}

# Show-Status prints what the task and the process say.
function Show-Status {
    $task = Get-Task
    if (-not $task) {
        Write-Log "task $TaskName is not registered"
        return
    }

    $info = $task | Get-ScheduledTaskInfo
    Write-Log "task      $TaskName"
    Write-Log "state     $($task.State)"
    Write-Log "last run  $($info.LastRunTime) result $($info.LastTaskResult)"
    Write-Log "next run  $($info.NextRunTime)"

    $exe = Resolve-Executable
    if (-not $exe) {
        Write-Log "process   unknown; the recorded executable path is gone, pass -Executable"
        return
    }
    if (-not (Test-Path -LiteralPath $exe)) {
        Write-Log "process   unknown; $exe no longer exists, pass -Executable to name the current one"
        return
    }

    $processes = @(Get-NodeProcess -Path $exe)
    if ($processes.Count -eq 0) {
        Write-Log "process   not running"
        return
    }
    foreach ($process in $processes) {
        Write-Log "process   PID $($process.ProcessId) started $($process.CreationDate)"
    }
}

# Start-Node starts the task.
function Start-Node {
    if (-not (Get-Task)) { Fail "task $TaskName is not registered; run -Action install first" }

    # A second copy of the same Node is not a second Node. The Server keeps one
    # connection per node id, so two processes running the same executable evict
    # each other in a loop, and the log fills with two processes fighting. The
    # running process is therefore reported and the start is refused.
    $exe = Resolve-Executable
    $running = @()
    if ($exe -and (Test-Path -LiteralPath $exe)) { $running = @(Get-NodeProcess -Path $exe) }
    if ($running.Count -gt 0) {
        foreach ($process in $running) {
            Write-Log "start: PID $($process.ProcessId) is already running $exe"
        }
        Write-Log "start: nothing was started; run -Action restart to replace it"
        return
    }

    Start-ScheduledTask -TaskName $TaskName
    Start-Sleep -Seconds 3
    Show-Status
}

# Stop-Node stops the task and then the process it left behind.
#
# Stopping the task terminates the command it started, but the Node is a child of
# that command, and a child is not always terminated with its parent. The leftover
# is therefore found by its exact executable path and stopped by process id, with
# the id printed first. A name-based stop would be a stop of somebody else's
# process on a host that runs more than one copy.
#
# The stop is not graceful: the Node does not get to close the channel cleanly.
# The Server sees the connection drop and the Node reconnects on the next start,
# so the cost is a short gap rather than a lost Node.
function Stop-Node {
    $task = Get-Task
    if (-not $task) { Fail "task $TaskName is not registered" }

    Stop-ScheduledTask -TaskName $TaskName
    Start-Sleep -Seconds 2

    $exe = Resolve-Executable
    $processes = @(Get-NodeProcess -Path $exe)
    foreach ($process in $processes) {
        Write-Log "stop: stopping PID $($process.ProcessId) ($($process.ExecutablePath))"
        Stop-Process -Id $process.ProcessId -Force
    }
    if ($processes.Count -eq 0) { Write-Log "stop: no process was left behind" }

    Show-Status
}

# Uninstall-Node removes the task and the launcher, and keeps the logs.
#
# The running process is stopped first. Unregistering a task does not stop what
# it started, so an uninstall that only unregisters leaves a Node serving files
# with no task left to stop it, and the operator has no way back except a manual
# kill by process id.
function Uninstall-Node {
    if (-not (Test-Administrator)) {
        Fail "uninstall needs an elevated session; open PowerShell as Administrator and run it again"
    }

    $task = Get-Task
    if ($task) {
        Stop-ScheduledTask -TaskName $TaskName
        Start-Sleep -Seconds 2

        $exe = Resolve-Executable
        foreach ($process in @(Get-NodeProcess -Path $exe)) {
            Write-Log "stop: stopping PID $($process.ProcessId) ($($process.ExecutablePath))"
            Stop-Process -Id $process.ProcessId -Force
        }

        Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
        Write-Log "unregistered task $TaskName"
    } else {
        Write-Log "task $TaskName was not registered"
    }

    $Directory = Resolve-LogDir
    if ($Directory -and (Test-Path -LiteralPath $Directory)) {
        $launcher = Join-Path $Directory $LauncherName
        if (Test-Path -LiteralPath $launcher) {
            Write-Log "removed $launcher"
            Remove-Item -LiteralPath $launcher -Force
        }

        if ($RemoveLogs) {
            foreach ($file in @(Get-ChildItem -LiteralPath $Directory -File -ErrorAction SilentlyContinue)) {
                Write-Log "removed $($file.FullName)"
                Remove-Item -LiteralPath $file.FullName -Force
            }
            if (Test-Path -LiteralPath $Directory) {
                Write-Log "removed $Directory"
                Remove-Item -LiteralPath $Directory -Force -Recurse
            }
        } else {
            Write-Log "kept the logs in $Directory; pass -RemoveLogs to delete them"
        }
    }

    $state = Join-Path $StateDir $StateFileName
    if (Test-Path -LiteralPath $state) {
        Write-Log "removed $state"
        Remove-Item -LiteralPath $state -Force
    }
}

# Dispatch. rotate is what the generated launcher calls, so it must work without
# an elevated session and without an executable path.
switch ($Action) {
    'install' { Install-Node }
    'uninstall' { Uninstall-Node }
    'status' { Show-Status }
    'start' { Start-Node }
    'stop' { Stop-Node }
    'restart' { Stop-Node; Start-Node }
    'rotate' {
        $Directory = Resolve-LogDir
        if (-not $Directory) {
            Fail "no log folder is known; pass -LogDir, or -Executable to name the Node this installation runs"
        }
        Invoke-LogMaintenance -Directory $Directory
    }
}
