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
`server_backup` (proto `JOB_TYPE_SERVER_BACKUP = 14`).

- The administrator chooses a **destination**, a **cron schedule**,
  **keep-last N** (1 to 365, default 14) and a **stream time limit** (10 to
  1440 minutes, default 240) under Settings, Server Backup. It is off by
  default. The settings live in the `settings` table as one JSON value
  (`self_backup.config`), and the outcome of the last run as another
  (`self_backup.outcome`), each encrypted like every setting and written as
  a single row under a lock, so a save and a finishing run cannot interleave
  their fields.
- The job goes to the destination's **maintenance agent**
  (`retention_agent_id`), the agent that already runs retention and checks
  there and therefore holds the storage credentials. It is queued through the
  destination queue with an exclusive lock, like retention.
- The agent calls a new server-streaming RPC, **`FetchServerBackup`**, over
  its existing mTLS channel, and pipes the stream into `restic backup --stdin
  --stdin-filename arkeep-server.tar.age --tag arkeep:server-self-backup
  --tag arkeep:server-key:<fingerprint>` in the destination's own
  repository, with the destination's own repository password. The second
  tag names the archive key the archive is encrypted to (below). If the
  stream breaks, the agent interrupts restic before closing its input, so a
  truncated archive is never saved as a snapshot. Then `restic forget --tag
  arkeep:server-self-backup --group-by '' --keep-last N`, without prune: the
  destination's own prune frees the space, and append-only destinations skip
  the forget. No grouping, so the newest N are kept across hosts and keys.
- **The tag is namespaced.** restic matches `--tag` exactly and
  case-sensitively, so `arkeep:server-self-backup` is never a tag a user
  chose by hand; a short tag such as `arkeep-server` could be, and forget
  would then have deleted the user's snapshots. Earlier builds of this
  feature used `arkeep-server`; no release carried it. Snapshots they left
  are not touched: they are not forgotten, not hidden and not deleted by the
  migration, and an administrator who made some can remove them with
  `restic forget --tag arkeep-server` after checking what that tag holds.
- Agents announce support with a new capability (`server_backup = 7`,
  column `agents.server_backup_available`, migration 000061). An older
  maintenance agent never receives the job; the page says why.
- The outcome (last run, status, error, last success) is recorded when the
  agent reports it, in `self_backup.*` settings, so it survives job log
  retention. A success records no error text. **Overdue** means no success
  since the cron fire that follows the later of the last success and the last
  configuration change, plus one hour. The dashboard shows last success, next
  run and overdue to admins.

### The archive is encrypted on the server

A destination's repository is shared: every agent with a backup policy to it
holds its password, and so can read every snapshot in it. The archive holds
the database (every repository password, every stored credential encrypted
under the server key) and the CA private key that signs agent certificates.
Stored as plain tar, any of those agents could read it, mint itself a client
certificate and impersonate any agent. So the server encrypts the archive
before a single byte leaves it:

- The archive is a tar stream encrypted with **age** to an **X25519
  recipient** (`arkeep-server.tar.age`). The agent streams and stores
  ciphertext; the repository password opens the restic snapshot, not its
  content.
- The age identities live in the encrypted setting `self_backup.identities`,
  that is in the database, encrypted under `ARKEEP_SECRET_KEY`. Agents never
  receive them. The first identity is created when the self-backup is
  enabled, so a kit exported before the first run already holds it.
- **Each key has a fingerprint**: the first 16 hexadecimal digits of the
  SHA-256 of its public key. A job records the fingerprint of the newest key
  when it is created (`jobs.params`), the archive streamed for it is
  encrypted to that key even if the key is rotated while the job waits, and
  the snapshot carries the tag `arkeep:server-key:<fingerprint>`. The server
  also records which destinations each key was used for
  (`self_backup.key_usage`).
- **Rotation appends.** Settings, Server Backup, "Rotate key" adds an identity
  that encrypts every archive from then on; older identities stay, because
  archives encrypted to them are still in the repositories. Every recovery
  kit carries all identities, as an age identity file, so the newest kit
  opens every self-backup still in any repository, and a kit exported before
  a rotation opens every archive made before it. Rotation makes the kit
  status stale until a new kit is exported.
- **Retirement removes a key** once nothing needs it:
  `POST /api/v1/settings/self-backup/retire-key` with the fingerprint. It is
  refused for the newest key, while a self-backup is queued or running, and
  while any repository the key was used for (and the configured one) still
  holds a snapshot tagged with it, or a self-backup without a key tag (which
  could be one); the repository is listed through its maintenance agent, and
  one that cannot be listed refuses too. The refusal says which repository
  and the command to run there first (`restic forget --tag
  arkeep:server-key:<fingerprint> --prune`). A destination deleted from
  Arkeep cannot be listed; the administrator checks that repository by hand
  and retires with `force`. The keyring holds at most 10 keys: rotation is
  refused at the cap, and the page lists every key.
- Restore needs only stock tools: `restic dump` the archive to a file,
  `age -d -i arkeep-server-keys.txt -o` it to another, then `tar -x -f`
  that, each checked before the next (the kit runs them with `set -eu`); a
  pipeline would hide a failed dump or decryption behind a successful
  `tar`.

Threat model: an attacker with the repository, its password and every
agent's credentials gets ciphertext. To read an archive they need an
identity, which exists only in the server's database (encrypted under the
server key, so they need both the database and the key, that is the server
itself) and in recovery kits (encrypted under the kit passphrase). An
attacker who already holds the server or a decrypted kit gains nothing from
the archive they did not already have.

Where the key lives was a choice between two designs:

- **(a) The identity exists only in kits**; the server holds the recipient.
  Enabling the self-backup would require exporting a kit first, and a lost
  kit would strand every archive with no way to recover it.
- **(b) The identities are stored in the database under the server key and
  copied into every kit** (chosen). Enabling needs nothing more; the server
  can always produce a new kit that opens every archive; the identities are
  exactly as protected as the repository passwords already stored beside
  them. The cost is that a compromised running server can read its own
  archives, which it could already reproduce from its live database.

### Who may fetch the archive

`FetchServerBackup` is guarded on several layers:

- **Certificate identity is required.** Under auto-PKI each agent is bound to
  its client certificate, so the `agent_id` of a request is proven. With an
  external TLS certificate or insecure mode, agents authenticate with the
  shared agent secret only and the `agent_id` is whatever the caller sends:
  any holder of the secret could claim to be the maintenance agent. The
  self-backup therefore refuses to run there (the page says why) and the RPC
  answers `FailedPrecondition`. Encryption alone would make the exposure
  ciphertext only, but streaming the server's own database to an
  unauthenticated caller is not a case worth supporting.
- Only the agent the job was assigned to, only for a `server_backup` job
  that is **running**. The agent reports the job running before it opens the
  stream, so a pending job, which no agent has started yet, gets nothing; a
  refused fetch does not use up the one fetch of the job.
- **One fetch per job** (a second one is refused), **one stream server
  wide** (a parallel one is refused with `ResourceExhausted`): each fetch
  copies the whole database to a temporary directory.
- A **deadline** (the stream time limit setting, 4 hours by default) and a
  **watch on the job**: when the job is cancelled, fails or is interrupted,
  the stream ends within seconds. The archive is written from its own
  goroutine and the handler returns on either, because a reader that stops
  reading blocks the stream on flow control and only the end of the RPC
  releases it.
- **The database copy stays next to the database.** It is written to
  `<data-dir>/.selfbackup-tmp/arkeep-selfbackup-*` (directory 0700, file
  0600), not to a shared `/tmp`, and that directory is never part of the
  archive. It is removed on every path out of the archive writer that the
  process survives, before the next stream may start. A crash or a kill
  while an archive is written leaves it behind: the server removes any such
  leftover when it starts, before it can write another archive.

### Archive content

- `arkeep-server/MANIFEST.json`: format 2, server version, driver, time, the
  recipient the archive was encrypted to, every entry, and the restore steps.
- `arkeep-server/arkeep.db`, made with `VACUUM INTO` (SQLite), or
  `arkeep-server/arkeep.pgdump`, made with `pg_dump --format=custom
  --no-owner --no-privileges` (PostgreSQL; the password goes in
  `PGPASSWORD`, never on the command line). Without `pg_dump` on the server
  the page says the database is unsupported instead of failing at night.
- `arkeep-server/data/...`: the data directory, with directory entries and
  each entry's permission bits (the `grpc` directory is 0700, private keys
  0600), owner and group 0 with no names. The SQLite database files are left
  out when they live there. A data directory that is a symbolic link (a
  common way to put it on another disk) is resolved first; links inside it
  are not followed.
- Under auto-PKI the archive **must** contain `grpc/ca.crt`, `grpc/ca.key`,
  `grpc/server.crt` and `grpc/server.key`; if one is missing the archive is
  refused instead of saving a backup that cannot bring the agents back.
- Ownership: extracted files, and every directory `mkdir -p` creates, belong
  to whoever runs the restore. When that is root, the kit gives the data
  directory (recursively) and the directory that holds the database (with
  an SQLite file) to the user the server runs as (`arkeep:arkeep` for a
  package, `100:101` for the Docker image), and keeps `grpc` at 0700. SQLite
  writes its journal next to the database file, so a root-owned database
  directory leaves the database read-only; a root-owned `grpc` leaves the
  CA unreadable. Those lines run only as root (`id -u` is 0); the block
  refuses a system directory such as `/var/lib` as the database directory,
  so the non-recursive `chown` can never take over a shared one.

### Self-backup snapshots are not ordinary snapshots

The archive's restic snapshot is never recorded in the `snapshots` table:
neither from the agent's report (the gRPC server skips jobs of type
`server_backup`) nor by the snapshot sync (snapshots tagged
`arkeep:server-self-backup` are skipped). It therefore never appears in the
snapshot list and cannot be downloaded or restored through Arkeep, which
would hand ciphertext to a restore job. Migration 000061 deletes the records
an earlier build made from the job report, matched by the job type exactly
(`jobs.type = 'server_backup'`, the same on SQLite and PostgreSQL); it
matches no tag, so no snapshot of anyone else is touched. The kit restores
the archive with restic and age.

### Recovery kit

We will let an administrator export, on demand, one encrypted file:

- **Content:** for every destination, its name, type, repository URL,
  repository password, the non-secret variables restic needs (a region, an
  SFTP host) with their values, and the **names** of the credential
  variables (`AWS_ACCESS_KEY_ID`, `RESTIC_REST_PASSWORD`, ...) without their
  values, with plain restic commands to list and restore. Plus
  `ARKEEP_SECRET_KEY`, every archive identity, and step by step how to
  restore the server from its self-backup, including ownership and modes.
  Storage credentials are never included: a kit alone opens no storage.
- **The agent secret is not included.** Under auto-PKI the server never
  checks it for an enrolled agent, which reconnects with its certificate; it
  only gates new enrollments, so the restored server can start with any
  value and a new one is set for future agents. With external TLS or insecure
  mode it authenticates every call and the original is needed, but the
  self-backup does not run there. The kit says so.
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
  an interactive session, a local account, the account's **current
  password** and, when the account has two-factor authentication, a
  **current TOTP code** (recovery codes are not accepted: they are for a lost
  device). That re-authentication stands in for a step-up Arkeep does not
  have; OIDC accounts cannot export (they have no local password to
  confirm), so an installation run only through SSO needs one local admin
  for this. Attempts are limited per address (5 a minute) and per account
  (5 in 15 minutes). These limiters live in the server's memory, like the
  login limiter: a restart resets them, and several server replicas would
  each count on their own. Arkeep has no persistent limiter to reuse; the
  password, the code and the cooling-off below do not depend on them.
- **Each authenticator code is accepted once.** The time step the code
  matched is recorded per account (`auth.totp_last_step.<user>`), and a code
  at the same or an earlier step is refused, so a code seen over a shoulder
  or in a proxy log cannot be replayed within its validity window. The
  record is shared with the login, two-factor enrollment and turning
  two-factor off: a code that signed in cannot export the kit.
- **Cooling-off after two-factor is turned off.** Turning two-factor off
  takes the password and a current code, but an administrator can reset
  another account's, and a code can be seen once. So the time it was last turned off is recorded
  (`users.two_factor_disabled_at`), and that account cannot export for 24
  hours after it, whether two-factor is on again by then or not. The refusal
  (403 `two_factor_recently_disabled`) and the kit status say when the
  export becomes possible. Without it, a stolen password and session could
  remove the second factor and export at once.
- **No API token, whatever its scope.** Every `/settings/self-backup*` and
  `/settings/recovery-kit` route, reads included, sits behind
  `RequireSession`, the middleware that already keeps API tokens off token
  management: it refuses any request authenticated with an API token.
  Scoped tokens (ADR 0032) carry their owner's role, so an admin's `write`
  token would otherwise reach these admin routes. The reads are guarded
  too: they name the destination that holds the server's database and when
  a key was last exported, and no integration needs them. A router test
  walks every route under those prefixes and fails if one lacks the guard
  or answers an admin-claims token.
- **Audit and record, atomically:** the audit entry (`recovery_kit.export`)
  and the export record are written in one database transaction **before**
  the file is sent; if either cannot be written the kit is withheld and
  nothing is recorded. Wrong passwords, wrong second factors and OIDC
  attempts are audited as `recovery_kit.export_failed`. The passphrase and
  the kit are never logged or stored; the response is `Cache-Control:
  no-store`.
- **Staleness:** the export record (one encrypted setting, so concurrent
  exports cannot interleave its fields) holds when, by whom, and a SHA-256
  fingerprint of what the kit must contain (server key, archive identities,
  self-backup destination, every destination's repository, password and
  variables). When the current fingerprint differs, the settings page and
  the dashboard say the kit is out of date.

## Consequences

- An installation can now survive the loss of its server host with no
  external tooling: the newest server snapshot is one `restic dump | age -d`
  away, and the kit says where it is and how to open it.
- The self-backup needs auto-PKI and a destination with a maintenance agent
  that is at least this version. A destination on the server host itself
  defeats the purpose; the page says so.
- The archive is held in memory only as a stream, but the SQLite copy or
  `pg_dump` output is written to `<data-dir>/.selfbackup-tmp` first (mode
  0600 in a 0700 directory) and removed afterwards, so the data directory
  needs free space the size of the database.
- A restored database always shows one interrupted `server_backup` job: the
  one that made the archive, which was running when its database was copied.
  It is expected and harmless.
- The kit is the most sensitive artefact Arkeep produces. Its strength is the
  passphrase's; the scrypt work factor is age's default. The audit record is
  what an administrator reviews if a kit is suspected to have leaked. The
  response, every step of which exists:
  1. **Archive key:** "Rotate key", then "Run now", so a new archive exists
     that the leaked kit cannot open.
  2. **Old archives:** in the self-backup repository, `restic forget --tag
     arkeep:server-key:<fingerprint> --prune` for every key the leaked kit
     carried (the page lists them), then "Retire" each of those keys. The
     server refuses until the repository no longer holds them.
  3. **Repository passwords:** for each destination, `restic key add` a new
     password and `restic key remove` the old key (or `restic key passwd`),
     then give Arkeep the new password with the destination's Import action
     (which stores it) or on each policy.
  4. **Storage credentials** are not in the kit, but rotate them at the
     provider if the leak may have reached them too.
  5. Export a new kit and destroy the old copies.

  The **server key** (`ARKEEP_SECRET_KEY`) cannot be rotated: Arkeep has no
  re-encryption of the stored settings and credentials under a new key. A
  leaked kit therefore exposes whatever is encrypted under it in any copy of
  the database the holder can also reach (a self-backup they can open, or
  one of an operator's own database backups). Steps 1 to 3 make the
  self-backups and repositories unreadable with the kit; a key rotation
  command would be a separate change.
- A future step-up mechanism (WebAuthn, or an OIDC `max_age` re-login)
  should replace the password check, and let SSO-only installations export.
- Tests: the archive round trip on SQLite and PostgreSQL, its encryption (no
  plaintext in the stream, another key cannot open it, the kit's keys can),
  required files, modes and a symlinked data directory, key creation and
  rotation, the key cap and retirement with each of its refusals; the gRPC
  refusals (other agent, wrong job type, pending or finished job, second
  fetch, parallel stream, no certificate identity, a retired key), the
  archive encrypted to the job's key after a rotation, the deadline and
  cancellation of a stalled stream; the working directory (mode, left out of
  the archive, swept at start); the agent's stdin backup, truncation, tags
  and a forget that spares foreign snapshots with the old, a case-different
  or a longer tag, against real restic; the kit's content, encryption and
  restore blocks (no pipeline, conditional chown); every refusal of the
  export endpoint (non-admin, API token, wrong password, missing, wrong or
  replayed TOTP, two-factor recently turned off by the user or an admin,
  weak passphrase, OIDC account, rate limit, audit failure); the route guard,
  walked and run directly with a token principal; migration 000061 on
  SQLite and PostgreSQL; the hidden snapshots.

## Alternatives considered

- **Run restic on the server.** Would need restic and rclone in the server
  image, storage credentials decrypted on the server, and a second execution
  path to maintain beside the agent's. Rejected for ADR 0003's reasons.
- **Write the backup to a local directory on the server.** Survives a broken
  database, not a lost host, which is the case that matters.
- **A dedicated repository or password for the self-backup.** It would be one
  more secret to keep outside the database, with nowhere obvious to keep it,
  and still readable by whichever agent writes it. Reusing the destination's
  repository puts the snapshot inside the kit's coverage for free; the age
  layer is what keeps its content from the other agents.
- **Encrypt the archive to a key held only in kits** (design (a) above).
  Rejected: enabling would depend on an export, and a lost kit would strand
  every archive.
- **Include storage credentials in the kit, or offer it as an option.** Turns
  a lost kit into immediate access to every backup. The administrator
  already manages those credentials with the storage provider; names are
  enough to know what to fetch.
- **OpenPGP or a custom AES format.** age is a small, audited, widely
  packaged format with stable passphrase and X25519 modes and
  implementations in several languages; it is the least surprising thing to
  decrypt years later.
- **Allow API tokens with an admin scope.** The kit is a break-glass export,
  not an integration point; there is no automation use worth the risk.

## References

- Roadmap item P1-07; issue #8 and PR #60 (documentation only).
- `server/internal/selfbackup` (`keys.go`, `retire.go`, `archive.go`),
  `server/internal/grpc/server_backup.go`,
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
