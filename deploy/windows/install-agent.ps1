<#
.SYNOPSIS
  Installs or upgrades the Arkeep agent as a Windows service.

.DESCRIPTION
  Run it from an elevated PowerShell (Windows PowerShell 5.1 or PowerShell 7).
  It gets arkeep-agent.exe (from a release, checked against the release's
  checksums.txt, or from -ExePath), copies it to -InstallDir, writes the
  configuration to %ProgramData%\Arkeep\agent.env, installs the ArkeepAgent
  service, starts it and waits until it runs. Nothing is asked: it is meant to
  run unattended, from a script or by an agent.

  Run again, it upgrades: it stops and removes the service, replaces the
  executable and installs the service again. An existing agent.env is kept
  unless -OverwriteConfig is given, and the agent keeps its identity.

.PARAMETER ServerAddr
  host:port of the Arkeep server's gRPC endpoint, for example backup.example.com:9090.
  Required on a first install.

.PARAMETER AgentSecret
  The agent secret of the server. Defaults to the ARKEEP_AGENT_SECRET environment
  variable. Required on a first install.

.PARAMETER ServerHttpAddr
  Public URL of the server's HTTP API, for enrollment behind a reverse proxy,
  for example https://arkeep.example.com.

.PARAMETER GrpcTlsCa
  Path of the CA certificate of a server that uses a private CA.

.PARAMETER Hostname
  Name of the agent in Arkeep (default: the host's name).

.PARAMETER ExePath
  Install this arkeep-agent.exe, or the release .zip that holds it, instead of
  downloading one.

.PARAMETER Version
  Release to download, as a tag such as v0.14.0 (default: the latest release).

.PARAMETER BaseUrl
  Where the release files are downloaded from (default: the GitHub release of
  Version). Needs arkeep-agent_windows_amd64.zip and checksums.txt.

.PARAMETER InstallDir
  Where the executable goes (default: C:\Program Files\Arkeep). Keep it a
  folder that only administrators can write: the service runs as SYSTEM.

.PARAMETER OverwriteConfig
  Replace an existing agent.env with the settings given.

.PARAMETER NoStart
  Install the service but do not start it.

.EXAMPLE
  .\install-agent.ps1 -ServerAddr backup.example.com:9090 -AgentSecret 'the-secret'

.EXAMPLE
  .\install-agent.ps1 -ExePath .\arkeep-agent.exe -ServerAddr backup.example.com:9090 -AgentSecret 'the-secret'
#>
[CmdletBinding()]
param(
    [string]$ServerAddr,
    [string]$AgentSecret = $env:ARKEEP_AGENT_SECRET,
    [string]$ServerHttpAddr,
    [string]$GrpcTlsCa,
    [string]$Hostname,
    [string]$ExePath,
    [string]$Version = 'latest',
    [string]$BaseUrl,
    [string]$InstallDir = (Join-Path $env:ProgramFiles 'Arkeep'),
    [switch]$OverwriteConfig,
    [switch]$NoStart
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3.0

$ServiceName = 'ArkeepAgent'
$Archive = 'arkeep-agent_windows_amd64.zip'
$ConfigFile = Join-Path $env:ProgramData 'Arkeep\agent.env'

function Test-Administrator {
    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

# Runs the agent and stops the script when it fails.
function Invoke-Agent {
    param([string]$Exe, [string[]]$Arguments)
    & $Exe @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "arkeep-agent $($Arguments -join ' ') failed with exit code $LASTEXITCODE"
    }
}

# Downloads the release archive and checks it against the release's checksums.txt.
function Get-ReleaseArchive {
    param([string]$Directory)
    if (-not $BaseUrl) {
        if ($Version -eq 'latest') {
            $BaseUrl = 'https://github.com/arkeep-io/arkeep/releases/latest/download'
        } else {
            $BaseUrl = "https://github.com/arkeep-io/arkeep/releases/download/$Version"
        }
    }
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $ProgressPreference = 'SilentlyContinue' # the progress bar makes Windows PowerShell 5.1 downloads very slow
    $zip = Join-Path $Directory $Archive
    $sums = Join-Path $Directory 'checksums.txt'
    Write-Host "Downloading $BaseUrl/$Archive"
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Archive" -OutFile $zip
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/checksums.txt" -OutFile $sums

    $expected = $null
    foreach ($line in Get-Content -LiteralPath $sums) {
        $fields = $line -split '\s+'
        if ($fields.Count -ge 2 -and $fields[1].TrimStart('*') -eq $Archive) {
            $expected = $fields[0]
        }
    }
    if (-not $expected) {
        throw "checksums.txt has no entry for $Archive"
    }
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $zip).Hash
    if ($actual -ne $expected) {
        throw "the checksum of $Archive does not match checksums.txt: expected $expected, got $actual"
    }
    return $zip
}

# Returns the path of arkeep-agent.exe to install, unpacking a zip when needed.
function Resolve-Executable {
    param([string]$Directory)
    $source = $ExePath
    if (-not $source) {
        $source = Get-ReleaseArchive -Directory $Directory
    }
    $source = (Resolve-Path -LiteralPath $source).Path
    if ($source -like '*.zip') {
        $unpacked = Join-Path $Directory 'unpacked'
        Expand-Archive -LiteralPath $source -DestinationPath $unpacked -Force
        $source = Join-Path $unpacked 'arkeep-agent.exe'
        if (-not (Test-Path -LiteralPath $source)) {
            throw "$Archive does not contain arkeep-agent.exe"
        }
    }
    return $source
}

if (-not (Test-Administrator)) {
    throw 'Run this script from an elevated PowerShell (Run as administrator).'
}

# A first install needs the server and the secret; an upgrade keeps the file.
$haveConfig = Test-Path -LiteralPath $ConfigFile
$haveSettings = [bool]($ServerAddr -or $AgentSecret -or $ServerHttpAddr -or $GrpcTlsCa -or $Hostname)
if (-not $haveConfig -and -not ($ServerAddr -and $AgentSecret)) {
    throw 'A first install needs -ServerAddr and -AgentSecret (or the ARKEEP_AGENT_SECRET environment variable).'
}
if ($haveConfig -and $haveSettings -and -not $OverwriteConfig) {
    Write-Warning "$ConfigFile exists and is kept. Pass -OverwriteConfig to replace it with the settings given."
    $haveSettings = $false
}

$work = Join-Path ([IO.Path]::GetTempPath()) ("arkeep-agent-install-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $work | Out-Null
$savedSecret = $env:ARKEEP_AGENT_SECRET
try {
    $source = Resolve-Executable -Directory $work
    $target = Join-Path $InstallDir 'arkeep-agent.exe'

    # An upgrade: stop and remove the service that uses the old executable.
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        Write-Host "Stopping and removing the existing $ServiceName service"
        Invoke-Agent -Exe $source -Arguments @('service', 'uninstall')
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    if ((Resolve-Path -LiteralPath $source).Path -ne $target) {
        Copy-Item -LiteralPath $source -Destination $target -Force
    }

    $installArgs = @('service', 'install')
    if ($haveSettings) {
        if ($ServerAddr) { $installArgs += @('--server-addr', $ServerAddr) }
        if ($ServerHttpAddr) { $installArgs += @('--server-http-addr', $ServerHttpAddr) }
        if ($GrpcTlsCa) { $installArgs += @('--grpc-tls-ca', $GrpcTlsCa) }
        if ($Hostname) { $installArgs += @('--hostname', $Hostname) }
        if ($OverwriteConfig) { $installArgs += '--overwrite-config' }
        # The secret goes in the environment of the installer, not on its
        # command line, where any process on the machine could read it.
        if ($AgentSecret) { $env:ARKEEP_AGENT_SECRET = $AgentSecret }
    }
    Invoke-Agent -Exe $target -Arguments $installArgs

    if ($NoStart) {
        Write-Host "Installed. Start it with: & '$target' service start"
    } else {
        Invoke-Agent -Exe $target -Arguments @('service', 'start')
        Invoke-Agent -Exe $target -Arguments @('service', 'status')
    }
} finally {
    if ($null -eq $savedSecret) {
        Remove-Item Env:\ARKEEP_AGENT_SECRET -ErrorAction SilentlyContinue
    } else {
        $env:ARKEEP_AGENT_SECRET = $savedSecret
    }
    Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
