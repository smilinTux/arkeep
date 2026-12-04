<#
.SYNOPSIS
  Exercises the Windows service of the agent for real: install, start, status,
  stop, recovery, uninstall, the permissions of the data directory and the
  logs. Run by .github/workflows/windows-service.yml on a Windows runner.

.DESCRIPTION
  It installs a service and writes to %ProgramData%\Arkeep, so it refuses to run
  unless ARKEEP_TEST_ALLOW_SERVICE_INSTALL=1: use a throwaway machine.

.PARAMETER Exe
  The arkeep-agent.exe to test, built from the tree under test.
#>
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Exe)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3.0

if ($env:ARKEEP_TEST_ALLOW_SERVICE_INSTALL -ne '1') {
    throw 'This test installs a Windows service and writes to %ProgramData%. Set ARKEEP_TEST_ALLOW_SERVICE_INSTALL=1 on a throwaway machine.'
}

$Exe = (Resolve-Path -LiteralPath $Exe).Path
$Installer = Join-Path $PSScriptRoot '..\deploy\windows\install-agent.ps1'
$Service = 'ArkeepAgent'
$DataDir = Join-Path $env:ProgramData 'Arkeep'
$LogFile = Join-Path $DataDir 'logs\agent.log'
$ConfigFile = Join-Path $DataDir 'agent.env'
# A folder with a space, like C:\Program Files\Arkeep, to prove the paths are quoted everywhere.
$InstallDir = Join-Path $env:ProgramFiles 'Arkeep Test'
$Installed = Join-Path $InstallDir 'arkeep-agent.exe'
$Secret = 'ci-secret-' + [Guid]::NewGuid().ToString('N')

$script:failures = 0
function Assert-That {
    param([bool]$Condition, [string]$Message)
    if ($Condition) {
        Write-Host "ok   $Message"
    } else {
        Write-Host "FAIL $Message"
        $script:failures++
    }
}

function Wait-Until {
    param([scriptblock]$Condition, [int]$Seconds, [string]$What)
    $deadline = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $deadline) {
        if (& $Condition) { return $true }
        Start-Sleep -Milliseconds 500
    }
    Write-Host "timed out waiting for $What"
    return $false
}

# Runs the agent and returns its exit code and output.
function Invoke-Native {
    param([string]$Path, [string[]]$Arguments)
    $previous = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    $output = & $Path @Arguments 2>&1 | Out-String
    $code = $LASTEXITCODE
    $ErrorActionPreference = $previous
    return [pscustomobject]@{ Code = $code; Output = $output }
}

function Get-ServiceInfo {
    return Get-CimInstance -ClassName Win32_Service -Filter "Name='$Service'"
}

# SYSTEM and Administrators are the only accounts allowed anywhere in the data directory.
function Test-Private {
    param([string]$Path, [bool]$Protected)
    $acl = Get-Acl -LiteralPath $Path
    $allowed = @('NT AUTHORITY\SYSTEM', 'BUILTIN\Administrators')
    $others = @($acl.Access | Where-Object { $allowed -notcontains $_.IdentityReference.Value })
    if ($others.Count -gt 0) {
        Write-Host ("  {0} also grants: {1}" -f $Path, (($others | ForEach-Object { $_.IdentityReference.Value }) -join ', '))
        return $false
    }
    if ($Protected -and -not $acl.AreAccessRulesProtected) {
        Write-Host "  $Path inherits its permissions"
        return $false
    }
    return $true
}

function Get-LogText {
    if (Test-Path -LiteralPath $LogFile) { return (Get-Content -LiteralPath $LogFile -Raw) }
    return ''
}

function Get-AgentEvents {
    try {
        return @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; ProviderName = $Service } -ErrorAction Stop)
    } catch {
        return @()
    }
}

# ---------------------------------------------------------------- build the release files
# A local web server stands in for the GitHub release, so that the installer's
# download, checksum and unpack steps run too.
$release = Join-Path ([IO.Path]::GetTempPath()) ("arkeep-release-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $release | Out-Null
$stage = Join-Path $release 'stage'
New-Item -ItemType Directory -Path $stage | Out-Null
Copy-Item -LiteralPath $Exe -Destination (Join-Path $stage 'arkeep-agent.exe')
Compress-Archive -Path (Join-Path $stage '*') -DestinationPath (Join-Path $release 'arkeep-agent_windows_amd64.zip')
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $release 'arkeep-agent_windows_amd64.zip')).Hash.ToLower()
Set-Content -LiteralPath (Join-Path $release 'checksums.txt') -Value "$hash  arkeep-agent_windows_amd64.zip" -Encoding ascii
Remove-Item -LiteralPath $stage -Recurse -Force
$port = 18080
$server = Start-Process -FilePath 'python' -ArgumentList @('-m', 'http.server', "$port", '--bind', '127.0.0.1', '--directory', $release) -PassThru -WindowStyle Hidden
Assert-That (Wait-Until { try { (Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$port/checksums.txt").StatusCode -eq 200 } catch { $false } } 30 'the local release server') 'a local release server answers'

$completed = $false
try {
    # ------------------------------------------------------------ the binary alone
    $version = Invoke-Native $Exe @('version')
    Assert-That ($version.Code -eq 0 -and $version.Output -match 'arkeep-agent') 'the agent runs and prints its version'
    $status = Invoke-Native $Exe @('service', 'status')
    Assert-That ($status.Code -ne 0 -and $status.Output -match 'not installed') 'status fails before the install'

    # ------------------------------------------------------------ install through the script
    $baseUrl = "http://127.0.0.1:$port"
    & $Installer -BaseUrl $baseUrl -InstallDir $InstallDir -ServerAddr '127.0.0.1:9' -AgentSecret $Secret -Hostname 'ci-windows'
    Assert-That $? 'install-agent.ps1 downloads, checks and installs the agent'
    Assert-That (Test-Path -LiteralPath $Installed) "the executable is in a folder with a space: $InstallDir"

    $info = Get-ServiceInfo
    Assert-That ($null -ne $info) 'the service exists'
    Assert-That ($info.State -eq 'Running') 'the service is running'
    Assert-That ($info.StartMode -eq 'Auto') 'the service starts automatically'
    Assert-That ($info.StartName -eq 'LocalSystem') 'the service runs as LocalSystem'
    Assert-That ($info.PathName -eq ('"' + $Installed + '"')) "the path to the executable is quoted: $($info.PathName)"
    $registry = Get-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Services\$Service"
    Assert-That ($registry.DelayedAutostart -eq 1) 'the automatic start is delayed'
    $failure = (& sc.exe qfailure $Service | Out-String)
    Assert-That (([regex]::Matches($failure, 'RESTART')).Count -ge 3) 'the recovery actions restart the service'
    $flag = (& sc.exe qfailureflag $Service | Out-String)
    Assert-That ($flag -match 'TRUE') 'the recovery actions also apply to an exit with an error'

    # ------------------------------------------------------------ permissions
    Assert-That (Test-Private $DataDir $true) 'the data directory is private to SYSTEM and Administrators'
    foreach ($p in @($ConfigFile, (Join-Path $DataDir 'state'), (Join-Path $DataDir 'logs'))) {
        Assert-That (Test-Private $p $false) "private: $p"
    }

    # ------------------------------------------------------------ the configuration and the log
    $config = Get-Content -LiteralPath $ConfigFile -Raw
    Assert-That ($config -match 'ARKEEP_SERVER_ADDR=127\.0\.0\.1:9') 'the configuration holds the server address'
    Assert-That ($config -match [regex]::Escape("ARKEEP_AGENT_SECRET=$Secret")) 'the configuration holds the secret'
    Assert-That (Wait-Until { (Get-LogText) -match 'starting arkeep agent' } 60 'the first log line') 'the agent logs to the file'
    $log = Get-LogText
    # The log is JSON: its backslashes are doubled.
    $jsonState = (Join-Path $DataDir 'state').Replace('\', '\\')
    Assert-That ($log.Contains($jsonState)) 'the agent uses the state directory under ProgramData'
    Assert-That ($log -match 'ci-windows') 'the agent read its settings from agent.env'
    Assert-That (-not ($log -match [regex]::Escape($Secret))) 'the secret is not in the log'
    Assert-That (Wait-Until { Test-Path -LiteralPath (Join-Path $DataDir 'state\restic.exe') } 60 'restic to be extracted') 'restic is extracted into the state directory'
    Assert-That (Test-Private (Join-Path $DataDir 'state\restic.exe') $false) 'the extracted restic is private too'
    Assert-That (@(Get-AgentEvents | Where-Object { $_.Id -eq 1 }).Count -ge 1) 'the Event Log has the start event'

    $status = Invoke-Native $Installed @('service', 'status')
    Assert-That ($status.Code -eq 0 -and $status.Output -match 'running') 'status succeeds while it runs'

    # ------------------------------------------------------------ stop and start
    $stop = Invoke-Native $Installed @('service', 'stop')
    Assert-That ($stop.Code -eq 0) 'stop succeeds'
    Assert-That ((Get-ServiceInfo).State -eq 'Stopped') 'the service is stopped'
    Assert-That ((Get-LogText) -match 'arkeep agent stopped cleanly') 'the agent shut down cleanly on the stop request'
    Assert-That (@(Get-AgentEvents | Where-Object { $_.Id -eq 3 }).Count -ge 1) 'the Event Log has the stop event'
    $status = Invoke-Native $Installed @('service', 'status')
    Assert-That ($status.Code -ne 0) 'status fails while it is stopped'
    $stopAgain = Invoke-Native $Installed @('service', 'stop')
    Assert-That ($stopAgain.Code -eq 0) 'stopping a stopped service succeeds'

    $start = Invoke-Native $Installed @('service', 'start')
    Assert-That ($start.Code -eq 0) 'start waits until the service runs'
    Assert-That ((Get-ServiceInfo).State -eq 'Running') 'the service runs again'

    # ------------------------------------------------------------ recovery from a crash
    $before = (Get-ServiceInfo).ProcessId
    Stop-Process -Id $before -Force
    Assert-That (Wait-Until { $i = Get-ServiceInfo; $i.State -eq 'Running' -and $i.ProcessId -ne 0 -and $i.ProcessId -ne $before } 120 'the service to restart') 'the service restarts after its process is killed'

    # ------------------------------------------------------------ a broken configuration is a fatal error
    $null = Invoke-Native $Installed @('service', 'stop')
    $good = Get-Content -LiteralPath $ConfigFile -Raw
    Add-Content -LiteralPath $ConfigFile -Value 'this line is not a setting'
    $start = Invoke-Native $Installed @('service', 'start', '--wait', '60s')
    Assert-That ($start.Code -ne 0) 'start fails when the configuration file is broken'
    Assert-That (-not ($start.Output -match [regex]::Escape($Secret))) 'the failure does not print the secret'
    Assert-That (Wait-Until { @(Get-AgentEvents | Where-Object { $_.Id -eq 4 -and $_.Message -match 'read configuration file' }).Count -ge 1 } 60 'the failure event') 'the Event Log has the failure, with the reason'
    Set-Content -LiteralPath $ConfigFile -Value $good -NoNewline
    $null = Invoke-Native $Installed @('service', 'stop')
    $start = Invoke-Native $Installed @('service', 'start')
    Assert-That ($start.Code -eq 0) 'start succeeds once the configuration is repaired'

    # ------------------------------------------------------------ upgrade: run the installer again
    & $Installer -BaseUrl $baseUrl -InstallDir $InstallDir -ServerAddr '127.0.0.1:9' -AgentSecret $Secret
    Assert-That $? 'running the installer again upgrades without an error'
    Assert-That ((Get-ServiceInfo).State -eq 'Running') 'the service runs after the upgrade'
    Assert-That ((Get-Content -LiteralPath $ConfigFile -Raw) -match 'ci-windows') 'the upgrade kept the configuration'

    # ------------------------------------------------------------ uninstall keeps the data
    $un = Invoke-Native $Installed @('service', 'uninstall')
    Assert-That ($un.Code -eq 0) 'uninstall succeeds'
    Assert-That ($null -eq (Get-ServiceInfo)) 'the service is gone'
    Assert-That (Test-Path -LiteralPath $ConfigFile) 'uninstall keeps the configuration'
    Assert-That ((Invoke-Native $Installed @('service', 'uninstall')).Code -eq 0) 'uninstall can be run again'

    # ------------------------------------------------------------ the install refuses a data directory it cannot trust
    $elsewhere = Join-Path ([IO.Path]::GetTempPath()) ("arkeep-junction-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $elsewhere | Out-Null
    Remove-Item -LiteralPath $DataDir -Recurse -Force
    & cmd.exe /C mklink /J "$DataDir" "$elsewhere" | Out-Null
    $refused = Invoke-Native $Installed @('service', 'install', '--server-addr', '127.0.0.1:9')
    Assert-That ($refused.Code -ne 0 -and $refused.Output -match 'link to another location') 'install refuses a data directory that is a junction'
    Assert-That ($null -eq (Get-ServiceInfo)) 'a refused install registers nothing'
    & cmd.exe /C rmdir "$DataDir" | Out-Null
    Remove-Item -LiteralPath $elsewhere -Recurse -Force

    # ------------------------------------------------------------ a fresh install, then purge
    $fresh = Invoke-Native $Installed @('service', 'install', '--server-addr', '127.0.0.1:9', '--agent-secret', $Secret)
    Assert-That ($fresh.Code -eq 0) 'install works on a machine without a data directory'
    Assert-That (Test-Private $DataDir $true) 'the new data directory is private'
    $again = Invoke-Native $Installed @('service', 'install')
    Assert-That ($again.Code -ne 0 -and $again.Output -match 'already installed') 'installing twice is refused'
    $purge = Invoke-Native $Installed @('service', 'uninstall', '--purge')
    Assert-That ($purge.Code -eq 0) 'uninstall --purge succeeds'
    Assert-That (-not (Test-Path -LiteralPath $DataDir)) 'purge deletes the data directory'
    $completed = $true
} finally {
    if ($failures -gt 0 -or -not $completed) {
        Write-Host '---- agent log ----'
        Write-Host (Get-LogText)
        Write-Host '---- Event Log ----'
        Get-AgentEvents | Select-Object -First 20 | ForEach-Object { Write-Host ("{0} id={1} {2}" -f $_.TimeCreated, $_.Id, $_.Message) }
    }
    # Leave the machine as found.
    if (Get-Service -Name $Service -ErrorAction SilentlyContinue) {
        $null = Invoke-Native $Installed @('service', 'uninstall', '--purge')
    }
    if (Test-Path -LiteralPath $InstallDir) { Remove-Item -LiteralPath $InstallDir -Recurse -Force -ErrorAction SilentlyContinue }
    if ($server) { Stop-Process -Id $server.Id -Force -ErrorAction SilentlyContinue }
    Remove-Item -LiteralPath $release -Recurse -Force -ErrorAction SilentlyContinue
}

if ($failures -gt 0) {
    throw "$failures check(s) failed"
}
Write-Host 'All checks passed.'
