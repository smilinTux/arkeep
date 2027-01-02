# Setting it up

`Status:` based on our own running setup, with example names · `Applies to:` `sk/release-8`

The steps and files we use, plus what we recommend to add. [What we run ourselves](#what-we-run-ourselves) says which is which. For every option, see [arkeep.io/docs](https://arkeep.io/docs/).

Contents: [the plan](#the-plan) · [1. The server](#1-the-server) · [2. Agents](#2-agents) · [3. Destinations](#3-destinations) · [4. Policies](#4-policies) · [5. Prove it](#5-prove-it) · [6. Alerts](#6-alerts) · [7. The server's own backup](#7-the-servers-own-backup) · [What we run ourselves](#what-we-run-ourselves) · [What we learned](#what-we-learned)

## The plan

```mermaid
flowchart LR
  subgraph M["Machines"]
    L["Linux servers and workstations"]
    W["Windows laptop"]
    N["Maintenance agent"]
  end
  S["skbackup server<br/>GUI :8080, agents :9090"]
  L & W & N -->|"dial out, mTLS :9090"| S
  L & W -->|"restic, encrypted here,<br/>backup key"| R[("Near: disk or NAS")]
  L & W -->|"restic, encrypted here,<br/>backup key"| O[("Far: S3 bucket")]
  N -->|"retention, prune, check,<br/>maintenance key"| R & O
  S -->|"overdue, failed, unusual"| A["Mail, chat, Healthchecks"]
```

Four rules:

1. **Two copies in two places.** One near, for speed. One far, for fire and theft.
2. **One machine may delete.** Only the maintenance agent gets a key with delete rights.
3. **The storage host also looks after itself.** ZFS snapshots and its own offsite copy run [without this server](https://github.com/smilinTux/skstacks/tree/main/v1/ansible/optional/skbackup), so one broken program cannot stop all backups.
4. **A backup counts once something was restored from it.**

## 1. The server

Build the images ([SOP, section 3](../../SOP.md#3-build)) and push them to your registry. Then pick one:

| Where | File |
|---|---|
| Docker Swarm behind Traefik (ours) | [`deploy/skbackup/docker-stack.yml`](../../deploy/skbackup/docker-stack.yml) |
| One machine with Docker Compose | [`deploy/docker/docker-compose.yml`](../../deploy/docker/docker-compose.yml), with your image |
| Kubernetes | [`deploy/helm/arkeep`](../../deploy/helm/arkeep), with your image |

```bash
cd deploy/skbackup
install -m 600 server.env.example server.env     # then fill in the three secrets
export SKBACKUP_IMAGE=registry.example.com/arkeep-server:sk-<commit>
export SKBACKUP_HOST=backup.example.com SKBACKUP_NODE=node-01
docker stack deploy -c docker-stack.yml skbackup
```

Open `https://backup.example.com` **within 15 minutes** and create the admin. After that the setup page closes until the server is restarted.

Three things to get right, all done in the stack file:

- The database is on a **local disk** of one node. SQLite locking does not work safely on NFS.
- Port 9090 goes **straight** to the server. A proxy that ends TLS there breaks the agents' certificates.
- `/assets/` has **no rate limit**. One page load fetches about 80 small files.

Keep `ARKEEP_SECRET_KEY` in your password manager as well. Without it, no stored password can be read again.

For single sign-on, add your provider under Settings, OpenID Connect. The redirect address is `https://backup.example.com/auth/oidc/callback`. Keep one local admin for the day the provider is down.

## 2. Agents

An agent connects out to the server and never listens on a port. Use the agent from the same build as the server, and always update the server first.

**Add agent** on the Agents page writes the commands for you:

![Add agent dialog with the install commands](images/add-agent.png)

| System | How |
|---|---|
| Linux | The binary from the build script in `/usr/local/bin`, the unit [`deploy/systemd/arkeep-agent.service`](../../deploy/systemd/arkeep-agent.service), settings in `/etc/arkeep/agent.env` (mode 0600) |
| Windows | [`deploy/windows/`](../../deploy/windows/README.md): a script installs the agent as a service |
| Home Assistant | [`deploy/home-assistant/`](../../deploy/home-assistant/README.md) |
| Docker host | [`deploy/docker/docker-compose.agent.yml`](../../deploy/docker/docker-compose.agent.yml) |

```bash
# /etc/arkeep/agent.env
ARKEEP_SERVER_ADDR=node-01.example.com:9090
ARKEEP_SERVER_HTTP_ADDR=https://backup.example.com
ARKEEP_AGENT_SECRET=<the value from server.env>
```

### A read-only agent

The agent runs as root, because it must read every file. On a machine with keys and live work, take the writing away. The server can then read that machine but not change it:

```bash
install -D -m 644 deploy/skbackup/10-readonly.conf /etc/systemd/system/arkeep-agent.service.d/10-readonly.conf
systemctl daemon-reload && systemctl restart arkeep-agent
```

The price: restores land in `/var/tmp/arkeep-restore` and you move them into place yourself.

## 3. Destinations

Use one near and one far destination. For a bucket:

1. Make a **private bucket** just for backups.
2. Make **two keys**, both limited to that bucket: one for backups, one for maintenance. What the backup key needs is in [ADR 0031](../adr/0031-keep-delete-rights-on-the-maintenance-agent-with-separate-credentials.md).
3. Turn on **versioning or hidden versions** with a lifecycle rule that keeps deleted files for about 30 days. That is the safety net when a key is stolen.
4. Add the destination, with both keys, and choose the **maintenance agent**: a machine that is always on and that few people can log in to.
5. Press **Test destination** once per key. It shows what the key really can do.

Good first values: keep 7 daily, 4 weekly and 6 monthly snapshots, prune a bucket once a week, and use the rolling check, which reads all data once per cycle.

## 4. Policies

A policy says what, from which machine, when, and to which destinations.

- Give every policy **its own time**. Backups to one destination wait for each other.
- Set an **upload limit** for anything that leaves the house.
- Turn on **exclude caches**, and exclude `node_modules`, virtual environments and build folders.
- Never back up the **file of a running database**. Stream a dump instead, as a command source:

| Database | Command source |
|---|---|
| PostgreSQL | `pg_dump -Fc -U app app` |
| MySQL, MariaDB | `mysqldump --single-transaction app` |
| SQLite | `/usr/local/bin/sqlite-stream /var/lib/app/app.db` |

[`sqlite-stream`](../../deploy/skbackup/sqlite-stream) copies a live SQLite database safely, checks the copy and streams it. Plain `cp` on a database in use gives a file that may not open.

## 5. Prove it

Do this for every new machine, before you rely on it:

1. Run the policy by hand. Look at the file count and size.
2. Run it again. It should add almost nothing.
3. Restore a folder to another place and compare it with the original:

   ```bash
   cd /srv/documents && find . -type f -print0 | sort -z | xargs -0 sha256sum > /tmp/before.txt
   cd /var/tmp/arkeep-restore/srv/documents && sha256sum --quiet -c /tmp/before.txt && echo identical
   ```

4. Open a restored database and run its own check, for example `PRAGMA integrity_check;`.

Files that changed since the backup show up as different. That is fine, as long as you can explain each one.

## 6. Alerts

**Nothing is sent until you add a channel.** Until then failures show only in the bell and on the dashboard.

1. Settings, Notifications: turn "job succeeded" messages off first. A backup every 15 minutes is otherwise 96 messages a day.
2. On the same page, add mail, a webhook or a chat service, and send a test.
3. Put a [Healthchecks](https://healthchecks.io) address on each important policy. Healthchecks also notices when the whole server is down, which the server cannot report itself.
4. For a policy that runs every few minutes, set its failure messages to Never and give it an overdue limit. You get one message when it stays broken, not one per run.
5. Set the overdue limit per policy when the automatic one does not fit, for example 72 hours for a laptop.

Prometheus can read `/metrics` with the token from `server.env`.

## 7. The server's own backup

Settings, Server Backup:

1. Choose a destination that is **not** on the server, and a time.
2. Press Run now and check the job.
3. Export the **recovery kit** and keep it offline, with its passphrase somewhere else.

With the kit you can open every repository with plain restic, even if the server never comes back. Steps: [backup-recovery.md](../operations/backup-recovery.md).

## What we run ourselves

| Part | Ours |
|---|---|
| Server | Docker Swarm behind Traefik, the stack file above, SQLite on a local disk, nightly copy of the database |
| Login | OpenID Connect, plus one local admin |
| Agents | Linux servers and workstations, one Windows laptop. Two of them read-only |
| Near copies | A storage server, and SFTP for the laptop |
| Far copies | S3 buckets, upload limit 4 MiB/s |
| Retention | 7 daily, 4 weekly, 6 monthly. Buckets pruned weekly |
| Integrity | Rolling check: everything read in 7 runs near, in 30 runs far |
| Databases | `sqlite-stream` as a command source |
| Overdue limits | 1 hour for the quarter-hourly jobs, 36 hours for a server, 72 hours for a laptop |
| Alerts | Telegram, for failures and overdue backups only |
| Proof | Each machine: files restored and compared, databases opened and checked |
| Still to do | Separate maintenance keys, self-backup with recovery kit |

## What we learned

| What happened | What we do now |
|---|---|
| A backup that never ran reported nothing | An overdue limit on every policy |
| `cp` of live SQLite files gave copies that could not be opened | `sqlite-stream` |
| A page load hit the proxy's rate limit and stayed blank | Assets without a limit |
| A backup target was a virtual machine that was down for hours | The far copy never depends on a machine of our own |
| After restoring the server's database, an old `-wal` file could be mixed in | Remove `arkeep.db-wal` and `arkeep.db-shm` before you put a database back |
| A newer server upgraded the database, and the old version could not open it | Copy the database before every upgrade. Going back means the old image **and** the old copy |
| The system's `sqlite3` called a healthy database damaged | Check a database with the SQLite version of its own program |
