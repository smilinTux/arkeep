# 0033. Back up the server through a maintenance agent, and export a passphrase-encrypted recovery kit

- **Status:** Proposed
- **Date:** 2026-12-03
- **Deciders:** Arkeep maintainers

## Context

Arkeep protects every machine but itself. Its database holds every policy,
destination and repository password; its data directory holds the CA that
signed every agent's certificate (and the JWT signing keys, when an operator
keeps them there instead of in memory); `ARKEEP_SECRET_KEY`
decrypts every stored credential. Today an administrator protects those with
their own cron job ([backup-recovery.md](../operations/backup-recovery.md)),
and most never do. When the server host is lost, the backups are intact on
their storage but nobody knows their repository passwords: the only copy was
in the database that was lost.

Issue #8 asked for exactly this and closed with documentation only (PR #60).
The roadmap item P1-07 asks for two things: a built-in, scheduled,
consistent backup of the server, and a break-glass kit that opens every
repository with plain restic when Arkeep itself is gone.

Constraints:

- The server has no restic. Restic is embedded in the agent
  ([0003](0003-restic-and-rclone-embedded-in-the-agent.md)), and the
  agent alone holds storage credentials at run time.
- A consistent copy is needed while the server runs: SQLite in WAL mode cannot
  be copied file by file, and PostgreSQL needs `pg_dump`.
- The self-backup must be restorable without Arkeep, and its password must be
  recoverable without the database it backs up.
- The kit concentrates every secret of the installation in one file. It must
  never be reachable by a program holding an API token
  ([0027](0027-read-only-api-tokens-for-programs-that-read-the-api.md)), and
  never be readable at rest without a passphrase only its owner knows.
- Arkeep has no step-up authentication (re-prompt for a second factor on a
  sensitive action).

## Decision

### Self-backup

We will run the server's backup on an agent, as a new job type
`server_backup` (proto `JOB_TYPE_SERVER_BACKUP = 11`).

- The administrator chooses a **destination**, a **cron schedule** and
  **keep-last N** (1 to 365, default 14) under Settings, Server Backup. It is
  off by default. The settings live in the `settings` table
  (`self_backup.*`), encrypted like every setting.
- The job goes to the destination's **maintenance agent**
  (`retention_agent_id`), the agent that already runs retention and checks
  there and therefore holds the storage credentials. It is queued through the
  destination queue with an exclusive lock, like retention.
- The agent calls a new server-streaming RPC, **`FetchServerBackup`**, over
  its existing mTLS channel. The server answers only the agent the job was
  assigned to, only for a `server_backup` job that is pending or running.
  The stream is a tar archive:
  - `arkeep-server/MANIFEST.json` (server version, driver, time, entries)
  - `arkeep-server/arkeep.db`, made with `VACUUM INTO` (SQLite), or
    `arkeep-server/arkeep.pgdump`, made with `pg_dump --format=custom
    --no-owner --no-privileges` (PostgreSQL; the password goes in
    `PGPASSWORD`, never on the command line). Without `pg_dump` on the server
    the page says the database is unsupported instead of failing at night.
  - `arkeep-server/data/...`, the data directory (CA and server certificate, and
    `jwt_*.pem` when present: by default the JWT keys live in memory only),
    without the SQLite database files when they live there.
- The agent pipes the stream into `restic backup --stdin --stdin-filename
  arkeep-server.tar --tag arkeep-server` in the destination's own repository,
  with the destination's own repository password. If the stream breaks, the
  agent interrupts restic before closing its input, so a truncated archive is
  never saved as a snapshot. Then `restic forget --tag arkeep-server
  --group-by tags --keep-last N`, without prune: the destination's own prune
  frees the space, and append-only destinations skip the forget.
- Agents announce support with a new capability (`server_backup = 5`,
  column `agents.server_backup_available`, migration 000061). An older
  maintenance agent never receives the job; the page says why.
- The outcome (last run, status, error, last success) is recorded when the
  agent reports it, in `self_backup.*` settings, so it survives job log
  retention. **Overdue** means no success since the cron fire that follows
  the later of the last success and the last configuration change, plus one
  hour. The dashboard shows last success, next run and overdue to admins.

Because the self-backup uses the destination's repository password, the
password is in the recovery kit like every other one: the self-backup is
recoverable with the kit and plain restic, without the database it contains.

### Recovery kit

We will let an administrator export, on demand, one encrypted file:

- **Content:** for every destination, its name, type, repository URL,
  repository password, the non-secret variables restic needs (a region, an
  SFTP host) with their values, and the **names** of the credential
  variables (`AWS_ACCESS_KEY_ID`, `RESTIC_REST_PASSWORD`, ...) without their
  values, with plain restic commands to list and restore. Plus
  `ARKEEP_SECRET_KEY`, and step by step how to restore the server from its
  self-backup. Storage credentials are never included: a kit alone opens no
  storage.
- **The server key is included.** Without it a restored database cannot
  decrypt any stored credential, and the administrators who lose a server are
  the ones who did not keep the key elsewhere. Anyone holding a decrypted kit
  already holds every repository password; the key adds the stored storage
  credentials, which still need the database (in the backups) and the
  storage access to reach.
- **Encryption:** age v1 ([age-encryption.org](https://age-encryption.org)),
  scrypt recipient with the passphrase typed at export, ASCII armor. The file
  starts with a plain-text header that names nothing about the installation
  and says how to decrypt with the standard `age` tool:
  `sed -n '/^-----BEGIN AGE ENCRYPTED FILE-----$/,$p' FILE | age -d`. The
  passphrase needs at least 16 characters, 8 of them different.
- **Access:** `POST /api/v1/settings/recovery-kit` requires the admin role,
  an interactive session (a new `RequireInteractiveSession` middleware refuses
  any API token, whatever its scope), a local account, and the account's
  **current password** in the request. That re-authentication stands in for a
  step-up Arkeep does not have; OIDC accounts cannot export (they have no
  local password to confirm), so an installation run only through SSO needs
  one local admin for this. Attempts are limited per address (5 a minute)
  and per account (5 in 15 minutes).
- **Audit:** every export is written to the audit log
  (`recovery_kit.export`) **before** the file is sent; if the audit record
  cannot be written the kit is withheld. Wrong passwords and OIDC attempts
  are audited as `recovery_kit.export_failed`. The passphrase and the kit are
  never logged or stored; the response is `Cache-Control: no-store`.
- **Staleness:** the export records when and by whom, and a SHA-256
  fingerprint of what the kit must contain (server key, self-backup
  destination, every destination's repository, password and variables),
  stored as an encrypted setting. When the current fingerprint differs, the
  settings page and the dashboard say the kit is out of date.

## Consequences

- An installation can now survive the loss of its server host with no
  external tooling: the newest server snapshot is one `restic dump` away, and
  the kit says where it is and how to open it.
- The self-backup needs a destination with a maintenance agent that is at
  least this version. A destination on the server host itself defeats the
  purpose; the page says so.
- The archive is held in memory only as a stream, but the SQLite copy or
  `pg_dump` output is written to a temporary directory first (mode 0600) and
  removed afterwards, so the server needs free space the size of its
  database.
- The kit is the most sensitive artefact Arkeep produces. Its strength is the
  passphrase's; the scrypt work factor is age's default. The audit record is
  what an administrator reviews if a kit is suspected to have leaked; the
  response then is to rotate the repository passwords and the server key.
- A future step-up mechanism (re-prompting TOTP or WebAuthn, or an OIDC
  `max_age` re-login) should replace the password check, and let SSO-only
  installations export.
- Tests: the archive round trip on SQLite and PostgreSQL, the gRPC refusals
  (other agent, wrong job type, finished job), the agent's stdin backup and
  truncation, the kit's content and encryption, and every refusal of the
  export endpoint (non-admin, API token, wrong password, weak passphrase,
  OIDC account, rate limit).

## Alternatives considered

- **Run restic on the server.** Would need restic and rclone in the server
  image, storage credentials decrypted on the server, and a second execution
  path to maintain beside the agent's. Rejected for ADR 0003's reasons.
- **Write the backup to a local directory on the server.** Survives a broken
  database, not a lost host, which is the case that matters.
- **A separate password for the self-backup repository.** It would be one
  more secret to keep outside the database, with nowhere obvious to keep it.
  Reusing the destination's repository and password puts the self-backup
  inside the kit's coverage for free.
- **Include storage credentials in the kit, or offer it as an option.** Turns
  a lost kit into immediate access to every backup. The administrator
  already manages those credentials with the storage provider; names are
  enough to know what to fetch.
- **OpenPGP or a custom AES format for the kit.** age is a small, audited,
  widely packaged format with a stable passphrase mode and implementations in
  several languages; it is the least surprising thing to decrypt years later.
- **Allow API tokens with an admin scope.** The kit is a break-glass export,
  not an integration point; there is no automation use worth the risk.

## References

- Roadmap item P1-07; issue #8 and PR #60 (documentation only).
- `server/internal/selfbackup`, `server/internal/grpc/server_backup.go`,
  `agent/internal/executor/server_backup.go`,
  `agent/internal/restic/wrapper.go` (`BackupFromReader`, `ForgetKeepLast`).
- `server/internal/recoverykit`, `server/internal/api/recovery_kit.go`.
- `docs/operations/backup-recovery.md`, section "Built-in server self-backup
  and recovery kit".
- [0003](0003-restic-and-rclone-embedded-in-the-agent.md),
  [0008](0008-short-lived-jwt-and-refresh-cookie-sessions.md),
  [0023](0023-auto-pki-per-agent-mtls-and-enrollment-authenticated-with-the-agent-secret.md),
  [0026](0026-repair-repositories-from-the-gui-under-a-destination-maintenance-mode.md),
  [0027](0027-read-only-api-tokens-for-programs-that-read-the-api.md).
