# Arkeep agent on Windows

On Windows the agent runs as a service named `ArkeepAgent`. It starts at boot, restarts
itself after a failure, reads its configuration from one file and writes its own log. No
scheduled task, wrapper script or third-party service manager is needed.

This page covers the unattended install, the configuration file, the logs and the service
commands. It is also published as [Run the agent as a Windows service](https://arkeep.io/docs/installation/agent-windows/).

## Requirements

- Windows 10, Windows Server 2016 or later, 64-bit Intel or AMD.
- An elevated PowerShell (Run as administrator) for the install, uninstall, start and stop.
- The server's gRPC address (`host:port`) and its agent secret.

## Install

Download the installer script of the release you are installing. Use the release tag in
the URL, so that the script and the agent come from the same release:

```powershell
$tag = 'vX.Y.Z'
Invoke-WebRequest "https://raw.githubusercontent.com/arkeep-io/arkeep/$tag/deploy/windows/install-agent.ps1" -OutFile install-agent.ps1
.\install-agent.ps1 -Version $tag -ServerAddr backup.example.com:9090 -AgentSecret 'your-agent-secret'
```

The second command is the whole install. It downloads `arkeep-agent_windows_amd64.zip` and
`checksums.txt` of that release, checks the archive against the checksum, copies
`arkeep-agent.exe` to `C:\Program Files\Arkeep`, writes the configuration, installs the
service, starts it and waits until it runs. Nothing is asked, so it is safe to run from a
deployment tool. It exits with an error if any step fails.

Useful parameters (`Get-Help .\install-agent.ps1 -Full` lists all of them):

| Parameter | Meaning |
|---|---|
| `-ServerAddr`, `-AgentSecret` | Required on a first install. The secret can also come from the `ARKEEP_AGENT_SECRET` environment variable. |
| `-ServerHttpAddr` | Public URL of the server's HTTP API for enrollment, such as `https://arkeep.example.com`, when the server is behind a reverse proxy. |
| `-GrpcTlsCa` | CA certificate file of a server that uses a private CA. |
| `-Hostname` | Name of the agent in Arkeep. |
| `-ExePath` | Install this `arkeep-agent.exe` (or release `.zip`) instead of downloading one, for machines without internet access. |
| `-InstallDir` | Where the executable goes. Default `C:\Program Files\Arkeep`. |
| `-OverwriteConfig` | Replace an existing `agent.env` with the settings given. |
| `-NoStart` | Install the service but leave it stopped. |

Run the script again to upgrade: it stops and removes the service, replaces the executable
and installs the service again. The configuration and the agent's identity are kept.

### Install by hand

The script is a thin layer over the agent's own `service` command. With the executable in
a folder that only administrators can write to:

```powershell
$env:ARKEEP_AGENT_SECRET = 'your-agent-secret'
& 'C:\Program Files\Arkeep\arkeep-agent.exe' service install --server-addr backup.example.com:9090
& 'C:\Program Files\Arkeep\arkeep-agent.exe' service start
```

`service install` takes the same flags and `ARKEEP_*` variables as the agent itself and
writes the ones you give to the configuration file. Pass the secret in the environment, as
above, to keep it off the command line.

## What the install sets up

- The service `ArkeepAgent`, running as LocalSystem, so that the agent can read every file
  it backs up (Windows VSS snapshots included) and restore files with their permissions.
- Start type Automatic (Delayed Start): the service starts shortly after boot, once the
  network is up.
- Recovery actions: restart after 10 seconds, then 30 seconds, then every minute after a
  crash or an exit with an error. The failure count resets after a day without one.
- `%ProgramData%\Arkeep`, readable only by SYSTEM and Administrators, holding the
  configuration, the agent's key and certificates, the extracted restic and rclone, the
  restic cache and the logs. The install checks the result and stops with an error when it
  cannot make the folder private: for example when it exists already and belongs to another
  user, or is a link to somewhere else.
- An Event Log source, `ArkeepAgent`.

The service runs the executable where the install found it, and that executable runs as
SYSTEM: keep it in a folder only administrators can write, such as `C:\Program Files\Arkeep`.
The install warns when it sits inside a user profile.

## Configuration

The agent reads `%ProgramData%\Arkeep\agent.env` at start. It is a list of `NAME=VALUE` lines
with the same names as the environment variables of the agent
([Agent configuration](https://arkeep.io/docs/reference/agent-config/)):

```text
ARKEEP_SERVER_ADDR=backup.example.com:9090
ARKEEP_AGENT_SECRET=your-agent-secret
#ARKEEP_SERVER_HTTP_ADDR=https://arkeep.example.com
#ARKEEP_LOG_LEVEL=debug
```

- Blank lines and lines starting with `#` or `;` are ignored.
- A value may be wrapped in one pair of single or double quotes. Nothing else is interpreted:
  a backslash in a path and a `#` in a secret are kept as they are.
- Windows PowerShell's UTF-8 byte order mark and CRLF line endings are accepted.
- The order of precedence is the one the agent uses elsewhere, extended by one level: a
  command line flag, then an environment variable (for the service, a machine-wide one),
  then the file, then the default.
- The service has no home directory worth keeping an identity in, so its default state
  directory is `%ProgramData%\Arkeep\state`, not `~\.arkeep`. Set `ARKEEP_STATE_DIR` in the
  file to use another one.

Restart the service after editing the file:

```powershell
arkeep-agent service stop
arkeep-agent service start
```

`ARKEEP_ENV_FILE` points the agent at a different file. On Windows the default file is read
by the agent when it runs from a console too; on other systems nothing is read unless
`ARKEEP_ENV_FILE` is set.

A broken line stops the agent with an error that names the line, never the value. The
`service` and `version` commands still work, so you can repair it.

## Logs

- `%ProgramData%\Arkeep\logs\agent.log` is the agent's log, one JSON object per line. It
  rotates at 10 MiB and keeps the last five files (`agent.log.1` to `agent.log.5`). Set
  `ARKEEP_LOG_LEVEL=debug` in the configuration file for more.
- `%ProgramData%\Arkeep\logs\agent-crash.log` receives what the Go runtime prints if the
  agent dies from a panic.
- The Windows Event Log (Application, source `ArkeepAgent`) gets the service's start (event
  1), stop request (2), stopped (3) and failures (4), including a configuration error that
  stops the agent before it can open its log:

```powershell
Get-WinEvent -FilterHashtable @{ LogName = 'Application'; ProviderName = 'ArkeepAgent' } | Select-Object -First 10
Get-Content -Wait -Tail 50 "$env:ProgramData\Arkeep\logs\agent.log"
```

## Commands

```text
arkeep-agent service install     create the service and the configuration
arkeep-agent service start       start it and wait until it runs (--wait 30s)
arkeep-agent service stop        stop it and wait until it has stopped (--wait 90s)
arkeep-agent service status      print the state; exit status 0 only when it runs
arkeep-agent service uninstall   stop and remove the service (--purge also deletes the data)
```

`start` also reports a service that ends within a few seconds of starting, with its exit code
and where to look. `status` works without elevation; the others need an elevated prompt.
The standard tools work too: `services.msc`, `sc.exe query ArkeepAgent`, `Get-Service ArkeepAgent`.

## Stop and shutdown

A stop request or a machine shutdown cancels the agent's work the way SIGTERM does on Linux:
the agent stops taking jobs, waits for the running one, and exits within 30 seconds. Windows
cannot send restic the interrupt that Linux does, so a running restic is not asked to stop:
it has 15 seconds to finish on its own, and is then ended. The job shows as failed and runs
again at the next schedule. The same happens when the agent runs from a console or a
scheduled task. Windows also gives a service only a few seconds at machine shutdown, so a
backup that is running at that moment may be cut off earlier.

## Uninstall

```powershell
arkeep-agent service uninstall           # keeps %ProgramData%\Arkeep: installing again brings back the same agent
arkeep-agent service uninstall --purge   # deletes it too: the agent then enrolls as a new one
```

The snapshots stay in their destinations either way.

## Notes for existing manual installs

If the agent runs from a scheduled task and a wrapper script, stop and delete the task first.
To keep the agent's identity, set `ARKEEP_STATE_DIR` in `agent.env` to the state directory the
task used, or copy that folder to `%ProgramData%\Arkeep\state`.

The service runs as SYSTEM, which has its own profile. rclone reads its configuration from
`C:\Windows\System32\config\systemprofile\AppData\Roaming\rclone\rclone.conf`, and drive letters
mapped by a user are not visible to it: use UNC paths (`\\server\share`).

## Not covered yet

- There is no MSI. GoReleaser builds one only in its paid edition, and a WiX build would need
  a Windows build job and a code-signing certificate in the release workflow. The PowerShell
  installer does the same job unattended.
- The executable is not code-signed.
- Windows on ARM has no agent build yet.
