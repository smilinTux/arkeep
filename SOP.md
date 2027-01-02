# skbackup: Standard Operating Procedures

skbackup is the SKWorld build of Arkeep: a Go server with a Vue GUI, and a Go agent per machine that runs restic and rclone. People use it in the browser, programs over the REST API.

`Status:` Active · `Version:` 0.14.1+sk&lt;commit&gt; · `Maturity-tier:` T0 · `Canonical-home:` branch `sk/release-9` of [smilinTux/arkeep](https://github.com/smilinTux/arkeep) · `Standard:` [SK_REPO_DOC_STANDARD](https://github.com/smilinTux/sk-standards/blob/main/standards/SK_REPO_DOC_STANDARD.md)

## 1. Overview

**Owns:** backup schedules, destinations, retention, integrity checks, restores, alerts, and the record of all of them.

**Does not own:** the data. Repositories are plain restic repositories on your storage. It also does not take ZFS snapshots, back up virtual machine images, or replace the [storage host's own backups](https://github.com/smilinTux/skstacks/tree/main/v1/ansible/optional/skbackup).

## 2. Architecture

```mermaid
flowchart LR
  U["Browser"] -->|"HTTPS, session"| P["Reverse proxy"]
  T["Programs, AI agents"] -->|"HTTPS, API token"| P
  P -->|":8080 GUI and REST"| S["arkeep-server"]
  S --- DB[("SQLite or PostgreSQL<br/>credentials AES-256-GCM")]
  S --- CA[("data dir: agent CA")]
  A1["arkeep-agent, backup"] -->|":9090 gRPC, mTLS"| S
  A2["arkeep-agent, maintenance"] -->|":9090 gRPC, mTLS"| S
  A1 -->|"restic: backup, restore<br/>backup key"| R[("restic repositories")]
  A2 -->|"restic: forget, prune, check<br/>maintenance key"| R
  S -->|"events"| N["Mail, chat, webhook, Healthchecks"]
```

One backup, from schedule to alert:

```mermaid
sequenceDiagram
  participant S as Server
  participant A as Agent
  participant R as Repository
  S->>A: job, with the key and limits it needs
  A->>R: restic backup (encrypted on the machine)
  A-->>S: progress, log lines
  A->>S: result per destination, snapshot id, sizes
  S->>S: compare with the last 14 snapshots
  alt looks unusual
    S->>S: hold retention, tell the admins
  end
  Note over S: every 5 minutes: is anything overdue?
```

| Port | What | Who may reach it |
|---|---|---|
| 8080/tcp | GUI, REST, `/health/live`, `/health/ready`, `/metrics` | the reverse proxy |
| 9090/tcp | gRPC for agents, mutual TLS | the agents, directly |

**Start here:**

1. `server/cmd/server/main.go`: every server setting, and how the parts are wired.
2. `server/internal/api/router.go`: every route and who may call it.
3. `agent/internal/executor/executor.go`: what an agent does with a job.
4. `agent/internal/restic/wrapper.go`: every restic call.
5. `server/internal/db/fork_migrations.go`: how our schema stays apart from upstream's.

## 3. Build

Needs Docker and git. For work on the code you also need the toolchain in [AGENTS.md](AGENTS.md#commands).

```bash
git fetch https://github.com/arkeep-io/arkeep --tags     # the version is taken from the nearest upstream tag
scripts/build-skbackup-images.sh .                       # local images, agent binary in bin/skbackup-<commit>/
scripts/build-skbackup-images.sh --registry registry.example.com --push .
```

The script refuses uncommitted changes, stamps the version `<upstream>+sk<commit>` and checks that the binary reports it.

## 4. Test

| Gate | Command | Blocks |
|---|---|---|
| Go, each of `shared`, `agent`, `server` | `go test -race -timeout 40m ./...` | every commit on a release branch |
| Lint, each module | `golangci-lint run ./...` | same |
| GUI | `pnpm test` and `pnpm build` in `gui` | same |
| Dependency pins | `bash scripts/check-pins.sh` | same |
| These docs | `python3 scripts/docs_check.py --repo <this repo>` from [sk-standards](https://github.com/smilinTux/sk-standards) | every pull request |
| Live check: 223 steps in a real browser, two real agents, results compared with plain restic | kept in our private operations repository | every release before it goes live |

## 5. Release / Deploy

A release branch `sk/release-N` is the newest upstream release, or a later state of its `develop`, plus our features.

**Deploy** ([setup](docs/skbackup/setup.md#1-the-server)):

1. Run all gates of section 4.
2. Copy the database, and test the copy:
   ```bash
   docker exec <server> sqlite3 /var/lib/arkeep/arkeep.db ".backup '/tmp/pre.db'"
   docker exec <server> sqlite3 /tmp/pre.db "PRAGMA integrity_check;"     # must say: ok
   docker cp <server>:/tmp/pre.db ./arkeep-before-upgrade.db
   ```
3. Update the server image. Wait for `GET /health/ready` to answer 200.
4. Update the agents. An agent refuses a server older than itself, so never the other way around. Agents from before `sk/release-9` keep working, without restore tests.
5. Run the live check.

**Roll back:** stop the server, put the saved database back, delete `arkeep.db-wal` and `arkeep.db-shm` next to it, start the old image. An old version cannot open a database that a newer one has upgraded, so the image alone is not enough.

**Front-end / Exposure:** tier 2 (Traefik) in our setup. Public route: the GUI host on `:443`, to port 8080. Port 9090 is for your own network or VPN only.

## 6. Configuration / Usage

Every setting is a flag or an environment variable. The ones that matter:

| Variable | Default | Meaning |
|---|---|---|
| `ARKEEP_SECRET_KEY` | none, required | Encrypts stored credentials. Keep a copy elsewhere |
| `ARKEEP_AGENT_SECRET` | none, required | Agents show it to enroll |
| `ARKEEP_DB_DRIVER`, `ARKEEP_DB_DSN` | `sqlite`, `./arkeep.db` | Database. Local disk for SQLite |
| `ARKEEP_DATA_DIR` | `./data` | The agents' CA. Losing it means enrolling every agent again |
| `ARKEEP_BASE_URL` | empty | Address in mails |
| `ARKEEP_SECURE_COOKIES` | `false` | Set `true` behind HTTPS |
| `ARKEEP_TRUSTED_PROXIES` | loopback | Whose `X-Forwarded-For` is believed |
| `ARKEEP_METRICS_TOKEN` | empty: `/metrics` is open | Token for Prometheus |
| `ARKEEP_TELEMETRY` | `true` | Set `false` to send no usage statistics |
| `ARKEEP_UPDATE_CHECK` | `true` | Set `false` to never ask GitHub for new versions |

Agents: `ARKEEP_SERVER_ADDR`, `ARKEEP_SERVER_HTTP_ADDR`, `ARKEEP_AGENT_SECRET`, `ARKEEP_AGENT_HOSTNAME`, `ARKEEP_LIMIT_UPLOAD`, `ARKEEP_LIMIT_DOWNLOAD`.

Secrets live in a file with mode 0600 or in your secret store, never in this repository.

**Retention:** set per destination. The [backup standard](https://github.com/smilinTux/sk-standards/blob/main/standards/BACKUP_AND_RETENTION_STANDARD.md) asks for 14 daily, 8 weekly, 12 monthly and 2 yearly. Ours are 7, 4 and 6 for now ([what we run](docs/skbackup/setup.md#what-we-run-ourselves)).

## 7. API / Reference

| What | Where |
|---|---|
| Guide for agents and scripts | `GET /llms.txt` on your server, [docs/ai-agents.md](docs/ai-agents.md) |
| OpenAPI 3.1 | `GET /api/v1/openapi.json` |
| Token scopes `read`, `operate`, `write` | [ADR 0030](docs/adr/0030-scoped-api-tokens-read-operate-and-write.md) |
| Agent protocol | `shared/proto/agent.proto` |

```bash
curl -sH "Authorization: Bearer $TOKEN" https://backup.example.com/api/v1/dashboard/health
```

## 8. Troubleshooting

| Symptom | Check |
|---|---|
| Agent offline | `journalctl -u arkeep-agent`, then port 9090 from that machine. A proxy that ends TLS in front of 9090 also looks like this |
| Agent refuses the server | The server is older than the agent. Update the server |
| Agent was reinstalled and is refused | Agents page, Reset identity, then restart the agent |
| Blank page, 429 in the browser's network list | The proxy limits `/assets/`. See the [stack file](deploy/skbackup/docker-stack.yml) |
| "the path is on the container's own filesystem" | The agent runs in a container without the host's disk. Mount it, and set `ARKEEP_DOCKER_HOST_ROOT` |
| Backup is overdue although nothing failed | The machine was off, or the job waits for its destination: Jobs, filter Pending |
| Retention removes nothing | An unusual backup is waiting for review, or snapshots are pinned |
| Prune fails, backups work | The destination has no maintenance key, or the key may not delete: Test destination |
| Server does not start after going back a version | The database is newer than the image. Put the saved copy back (section 5) |
| Setup page is closed on a new server | It closes 15 minutes after the start. Restart the server |

## 9. Maturity-tier + Version reference

- **Maturity tier:** T0, classical. Inventory: [docs/crypto-architecture.md](docs/crypto-architecture.md). Follows [CRYPTOGRAPHY_STANDARD](https://github.com/smilinTux/sk-standards/blob/main/standards/CRYPTOGRAPHY_STANDARD.md) on honest claims. T1 (agility) is not claimed.
- **Phase:** Active.
- **Version:** upstream's SemVer plus build metadata, for example `0.14.1+sk9333258`. `arkeep-server version` and `arkeep-agent version` report it.
- **Changes:** [CHANGELOG.md](CHANGELOG.md).

<!-- docs-evidence
verified: 2026-12-31
checks:
  - name: server listens on 8080 and 9090 by default
    run: grep -q '"ARKEEP_HTTP_ADDR", ":8080"' server/cmd/server/main.go && grep -q '"ARKEEP_GRPC_ADDR", ":9090"' server/cmd/server/main.go
  - name: every ARKEEP_ variable in this SOP exists in the code
    run: for v in $(grep -oE 'ARKEEP_[A-Z_]+[A-Z]' SOP.md | sort -u); do grep -rqw --include=*.go "$v" server agent || { echo "$v"; exit 1; }; done
  - name: health, metrics and agent guide routes exist
    run: grep -q '"/health/ready"' server/internal/api/router.go && grep -q '"/metrics"' -r server/internal/api && grep -q '"/llms.txt"' server/internal/api/router.go
  - name: fork migrations keep their own folder and version table
    run: test -d server/internal/db/migrations_sk && grep -q '"schema_migrations_sk"' server/internal/db/fork_migrations.go
  - name: build script, stack file, read-only unit and sqlite-stream are in place
    run: test -x scripts/build-skbackup-images.sh && test -f deploy/skbackup/docker-stack.yml && test -f deploy/skbackup/10-readonly.conf && test -x deploy/skbackup/sqlite-stream
  - name: the start here files exist
    run: test -f server/cmd/server/main.go && test -f server/internal/api/router.go && test -f agent/internal/executor/executor.go && test -f agent/internal/restic/wrapper.go
  - name: every local link and image in the skbackup docs resolves
    run: python3 scripts/check-doc-links.py README.md SOP.md CHANGELOG.md AGENTS.md docs/crypto-architecture.md docs/skbackup
-->
