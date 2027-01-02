# Arkeep — Backup & Disaster Recovery

This guide covers how to back up the Arkeep server itself and how to recover
from common failure scenarios. It is distinct from the backups Arkeep manages
for your machines — this is about protecting the Arkeep installation.

---

## What needs to be backed up

| Component | Location | Why it matters |
|---|---|---|
| **Database** | `--db-dsn` (SQLite file or PostgreSQL) | All configuration: policies, agents, destinations, users, jobs, audit log |
| **Data directory** | `--data-dir` | Private CA key + server/client TLS certificates. Losing this requires re-enrolling all agents |
| **Secret key** | `ARKEEP_SECRET_KEY` env var | AES-256 key used to encrypt stored credentials (destination passwords, SMTP password, webhook secret). Losing this makes all encrypted values unreadable |

> **Your actual backup data** (Restic repositories) lives on the destinations you
> configured (S3, SFTP, local path, etc.) and is completely independent of the
> Arkeep server. A total server loss does not affect Restic repository integrity.

---

## Built-in server self-backup and recovery kit

Since this release Arkeep can back itself up, and export a recovery kit that
opens every repository without Arkeep ([ADR 0100](../adr/0100-back-up-the-server-through-a-maintenance-agent-and-export-a-passphrase-encrypted-recovery-kit.md)).
The manual methods below still work and remain the way to go for PostgreSQL
servers without `pg_dump`, or when you want the copy outside any repository.

### Set up the self-backup

1. The server must use its own PKI (auto-PKI, the default): with an external
   TLS certificate or insecure mode agents are not bound to a certificate,
   and the self-backup refuses to run (the page says why).
2. Pick a destination that is **not** on the server host and has a
   maintenance agent (destination page, Maintenance). That agent runs the
   self-backup and must be at this version or later.
3. Settings, Server Backup: enable it, choose the destination, a cron schedule
   (default `30 2 * * *`, server time zone) and how many server snapshots to
   keep (default 14). The stream time limit (default 240 minutes) bounds one
   transfer of the archive to the agent; raise it only for a large database
   over a slow link. Save, then **Run now** once and check the job.
   Enabling creates the **archive key**; export a recovery kit now (below):
   it is the only copy of the key outside the server.
4. Each run stores one restic snapshot tagged `arkeep:server-self-backup`
   and `arkeep:server-key:<fingerprint>` (the archive key it is encrypted
   to) in that destination's repository, containing `arkeep-server.tar.age`:
   a tar
   archive encrypted with age, on the server, to the archive key. The other
   agents that write to the same repository hold its password and can list
   the snapshot, but cannot read its content. Decrypted, it holds:

   | Entry | Content |
   |---|---|
   | `arkeep-server/MANIFEST.json` | Format, server version, database driver, time, the key it was encrypted to, every entry, the restore steps |
   | `arkeep-server/arkeep.db` | SQLite copy made with `VACUUM INTO` (SQLite servers) |
   | `arkeep-server/arkeep.pgdump` | `pg_dump --format=custom` output (PostgreSQL servers; needs `pg_dump` on the server host or image) |
   | `arkeep-server/data/` | The data directory, with modes: `grpc/` (0700) with the CA and server certificate and keys, which must be present, plus `jwt_private.pem`/`jwt_public.pem` if you placed them there (by default JWT keys are in memory only). A data directory that is a symbolic link is followed. |

   It does **not** contain `ARKEEP_SECRET_KEY` or `ARKEEP_AGENT_SECRET`.
   Keep the server key in your vault, and in the recovery kit.

   The server image has no `pg_dump`: a server in Docker on PostgreSQL shows
   the self-backup as unsupported. Back that database up with the manual
   method in [PostgreSQL](#postgresql) below. On SQLite the image needs
   nothing more.

These snapshots are not listed under Snapshots and cannot be restored from
the GUI: only the recovery kit with plain restic and age opens them. After
each run, all but the newest N snapshots tagged `arkeep:server-self-backup`
are forgotten; nothing with another tag is touched.

While a run writes its archive, the server keeps a copy of the database in
`<data-dir>/.selfbackup-tmp` (mode 0700), so the data directory needs free
space the size of the database. The copy is removed when the run ends, and
any copy a crash left behind is removed when the server starts.

**Rotating the archive key.** Settings, Server Backup, Archive key, Rotate
key. The new key encrypts every archive from the next run on; the old keys
stay on the server and in every new kit, because older archives still need
them. After a rotation the kit status turns stale: export a new kit. The
server keeps at most 10 keys.

**Retiring an archive key.** Once no repository holds a self-backup
encrypted to an older key, Retire removes it from the server, and kits
exported afterwards no longer carry it. Forget those snapshots first, in
each repository the key was used for:

```bash
restic forget --tag arkeep:server-key:<fingerprint> --prune
```

The server lists those repositories through their maintenance agents and
refuses while one still holds such a snapshot, while its agent is offline,
or while a self-backup is running. If a destination that held self-backups
with that key was deleted from Arkeep, its repository cannot be checked:
forget them there by hand, then use "Retire anyway".

The dashboard shows admins the last success and the next run, and warns when
the self-backup is off, overdue or failing. Overdue follows the dashboard's
staleness rule: no success for longer than twice the longest interval of its
schedule, rounded up to the hour and at least two hours (stale_after_hours
in the fleet health), so one missed run is tolerated and two are not.
Failing means the last run failed, was cancelled or was interrupted.

### Export the recovery kit

Settings, Server Backup, Recovery kit. You need a **local** admin account
(OIDC accounts cannot export: there is no password to confirm), your current
password, the current code of your authenticator app if your account uses
two-factor authentication, and a passphrase of at least 16 characters. Each
code exports once: for a second export, wait for the next code. If
two-factor authentication was turned off on your account (by you or an
administrator) in the last 24 hours, the export is refused until then, even
if it is on again; the page says from when. API tokens reach none of these
settings, whatever their scope. Arkeep keeps
neither the passphrase nor the file; every export is in the audit log, and
the kit is withheld if the audit entry cannot be written.

The file (`arkeep-recovery-kit-YYYY-MM-DD.txt`) holds, encrypted: every
destination's repository URL and password, the non-secret variables restic
needs, the **names** of the credential variables (not their values), the
server key, every archive key, and the restore steps below. Store it offline,
away from the backups, and test that it opens:

```bash
sed -n '/^-----BEGIN AGE ENCRYPTED FILE-----$/,$p' arkeep-recovery-kit-YYYY-MM-DD.txt | age -d > kit.md
```

`age` is packaged by most distributions and Homebrew (`age`), and any
implementation of the age v1 format works. Export a new kit, and destroy the
old one, whenever the page says the kit is out of date: a destination, a
repository password, the archive key or the server key changed since.

**If a kit may have leaked** (check the audit log for
`recovery_kit.export`):

1. Rotate the archive key, then Run now: the new archive is one the leaked
   kit cannot open.
2. In the self-backup repository, forget and prune the snapshots of every key
   the leaked kit carried (`restic forget --tag
   arkeep:server-key:<fingerprint> --prune`, fingerprints on the page), then
   Retire those keys.
3. Change each repository password, in this order: `restic key add` a new
   one; give Arkeep the new password through the destination's Import (it
   stores it) or the policies; check that a backup and a snapshot sync work
   with it; only then `restic key remove` the old key. Removing it first
   stops every backup to that repository until Arkeep has the new one.
4. If the leak may reach your storage credentials, rotate them at the
   provider; the kit holds only their names.
5. Export a new kit and destroy every old copy.

A new repository password does not fully revoke a leaked one. restic's
master key never changes: the password only unlocks it, so anyone who opened
the repository with the old password and kept the key file (or a copy of
the repository) can still decrypt everything in it. Full revocation needs a
new repository: `restic init` it, copy the snapshots over with `restic copy
--from-repo <old repository>`, point the destination at it, then delete the
old repository at the provider.

`ARKEEP_SECRET_KEY` cannot be rotated: Arkeep has no way to re-encrypt its
stored settings under a new key. The leaked kit keeps opening anything
encrypted under it in a copy of the database its holder can also reach,
which steps 1 to 3 remove for the self-backups and repositories.

### Restore the server from its self-backup

On a new host, with the same Arkeep version installed but not started. The
kit has these commands with your values filled in:

```bash
# The archive keys, copied from the kit into a file only you can read.
umask 077
cat > arkeep-server-keys.txt <<'KEYS'
# created: ...
# public key: age1...
AGE-SECRET-KEY-1...
KEYS

# From the kit: the destination's repository, password and variables,
# plus the storage credentials from your provider or vault.
export RESTIC_REPOSITORY='...' RESTIC_PASSWORD='...'

# Fetch, decrypt and extract, stopping at the first error; the encrypted
# and decrypted archives are removed however it ends.
(
set -eu
umask 077
trap 'rm -f arkeep-server.tar.age arkeep-server.tar' EXIT
restic snapshots --tag arkeep:server-self-backup
restic dump --tag arkeep:server-self-backup latest /arkeep-server.tar.age > arkeep-server.tar.age
age -d -i arkeep-server-keys.txt -o arkeep-server.tar arkeep-server.tar.age
mkdir arkeep-restore
tar -x -f arkeep-server.tar -C arkeep-restore
cat arkeep-restore/arkeep-server/MANIFEST.json
)

# Put the files back, with the server stopped (SQLite shown; PostgreSQL
# below). OWNER is the user the server runs as.
(
set -eu
DATA=/var/lib/arkeep/data            # the server's --data-dir
DB=/var/lib/arkeep/arkeep.db         # the server's --db-dsn
OWNER=arkeep:arkeep                  # 100:101 for the Docker image
DIR=$(dirname "$DB")
case "$DIR" in /|/var|/var/lib|/usr|/usr/local|/etc|/opt|/srv|/home) echo "put the server's files in a directory of their own, not $DIR" >&2; exit 1;; esac
mkdir -p "$DATA" "$DIR"
cp -a arkeep-restore/arkeep-server/data/. "$DATA"/
# Leftovers of a database that was not closed cleanly: SQLite would replay
# them into the restored file.
rm -f "$DB-wal" "$DB-shm" "$DB-journal"
cp arkeep-restore/arkeep-server/arkeep.db "$DB"
chmod 700 "$DATA"/grpc
# As root, every file copied and directory created belongs to root: give
# them to OWNER.
if [ "$(id -u)" = 0 ]; then
  chown -R "$OWNER" "$DATA"
  chown "$OWNER" "$DIR" "$DB"
fi
)
rm -rf arkeep-restore arkeep-server-keys.txt
```

**PostgreSQL.** The kit restores the dump into a new, empty database that
the server's own role owns, instead of copying `arkeep.db`:

```bash
PGDB=arkeep                          # the database name in --db-dsn: absent, or empty
APP_ROLE=arkeep                      # the role in --db-dsn, which will own every object
PG="sudo -u postgres"                # runs a client as a database superuser
# tables, partitioned tables, views, materialized views and foreign tables outside the system schemas; large objects are not counted (the server keeps none)
N=$($PG psql -XtAq -d "$PGDB" -c "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'" 2>/dev/null || true)
case "$N" in
  '') ;;                                   # no such database yet
  0) $PG dropdb "$PGDB" ;;                 # empty, as docker-compose.postgres.yml creates it
  *) echo "database $PGDB already holds $N tables or views: restore into an empty one" >&2
     echo "if they are only the schema a briefly started server created, drop it by hand ($PG dropdb $PGDB) and run this again" >&2; exit 1 ;;
esac
$PG createdb -O "$APP_ROLE" "$PGDB"
$PG pg_restore --no-owner --role="$APP_ROLE" --dbname "$PGDB" < arkeep-restore/arkeep-server/arkeep.pgdump
```

The shipped `docker-compose.postgres.yml` creates an empty `arkeep`
database when its volume is new (`POSTGRES_DB`). The block drops a database
of that name only while it holds no table, view or foreign table, and
creates it again owned by `APP_ROLE`; a database with any of them stops the
block, so a restore never overwrites one. If what it holds is only the
schema a server created when it was started briefly against the new
database, drop the database by hand (`$PG dropdb "$PGDB"`) and run the block
again. Large objects are not counted: the server keeps none. With that compose file, `PG="docker exec -i -e PGUSER=arkeep
arkeep-postgres"` and `APP_ROLE=arkeep`.

Without `--no-owner --role`, a restore run as the superuser leaves every
table owned by the superuser, and the server gets permission denied on its
own tables. With PostgreSQL in a container, run both clients there:
`PG="docker exec -i -e PGUSER=<superuser> <postgres container>"`; the dump
is read from standard input, so it stays on the host.

**Docker, Compose and Swarm.** Stop the server first (`docker service scale
<service>=0`, or `docker stop <container>`): Swarm's default update order
stops the old task before starting the new one, but a restore under a
running server is overwritten by it. If the volume was removed, create it
again (`docker volume create <volume>`). Run the block on the host, with
`OWNER=100:101` and `DATA` and `DB` under the host path of the volume or
bind mount mounted at `/var/lib/arkeep`; for a named volume:

```bash
MP=$(docker volume inspect <volume> -f '{{.Mountpoint}}')
# then, in the block: DATA="$MP/data" DB="$MP/arkeep.db" OWNER=100:101
```

Then start it again (`docker service scale <service>=1`, or `docker start
<container>`). On NFS with `root_squash`, root cannot `chown`: run the block
on the NFS server, or as uid 100.

After a restore as root without the `chown`, the server refuses to start: it
cannot write next to its SQLite database (the directory `mkdir -p` created
belongs to root, and SQLite writes its journal there) and cannot read its CA
key. The block runs the `chown` only as root, so the same commands work for
a restore as the service user.

Start the server with `ARKEEP_SECRET_KEY` from the kit and the same
`--data-dir` and `--db-dsn`. Agents reconnect with their existing
certificates. Backups made after the restored snapshot are in the
repositories; Arkeep lists them at the next snapshot sync (or Sync on the
destination page).

`ARKEEP_AGENT_SECRET` is not in the kit. The server needs one to start, and
new agents enroll with it, but enrolled agents authenticate with their
certificates: set a new value and keep it for future enrollments.
(Installations on an external TLS certificate or insecure mode authenticate
every agent call with that secret and need the original; the self-backup
does not run on those.)

**Testing a restore next to a live server.** A restored copy starts with the
self-backup enabled, on the same schedule, the same destination and the
same agents' certificates. Started beside the live server, it would write
its own snapshots into the live repository, and its forget would count them
against the live server's keep count. A self-backup runs only through a connected
agent, so start a test copy with its agent port closed
(`ARKEEP_GRPC_ADDR=127.0.0.1:9090`), turn the self-backup off under
Settings, Server Backup, and only then let any agent reach it.

Two things look odd after a restore and are expected:

- The job list shows one **interrupted** server backup job: the one that made
  the archive, which was still running when its database was copied.
- The restored database may not know about a kit exported after that
  snapshot: the page then says no kit was exported. Your kit still works;
  export a new one once the server is back, and destroy the old copy.

The procedure is exercised end to end in the pull request that introduced it,
with the kit's blocks run verbatim: self-backup on a schedule, kit export,
`/var/lib/arkeep` removed entirely, restore with only the kit, restic and
age, once as the service user and once as root, each time the server started
as the service user, logged in, and ran a new self-backup.

---

## SQLite

### Scheduled backup (recommended)

Use the provided script ([scripts/backup-arkeep-db.sh](../../scripts/backup-arkeep-db.sh))
for regular automated backups. Set `ARKEEP_DEPLOY_MODE` to match your installation:

| Deployment | `ARKEEP_DEPLOY_MODE` |
|---|---|
| Binary / systemd | `standalone` (default) |
| Docker Compose | `docker` |
| External PostgreSQL | `postgres` |
| Helm / Kubernetes | use the CronJob in the [Helm section](#helm--kubernetes) below |

```bash
# Copy the script
sudo cp scripts/backup-arkeep-db.sh /usr/local/bin/arkeep-backup
sudo chmod +x /usr/local/bin/arkeep-backup

# Edit paths at the top of the script to match your installation
sudo nano /usr/local/bin/arkeep-backup

# Test it manually first
sudo /usr/local/bin/arkeep-backup

# Add a daily cron job (runs at 03:00)
echo "0 3 * * * root /usr/local/bin/arkeep-backup" | sudo tee /etc/cron.d/arkeep-backup
```

### Manual one-off backup

```bash
# Safe to run while the server is running: .backup uses SQLite's online backup API
sqlite3 /var/lib/arkeep/arkeep.db \
  ".backup '/var/backups/arkeep/arkeep-$(date +%Y%m%d-%H%M%S).db'"

# Verify the backup is not corrupt
sqlite3 /var/backups/arkeep/arkeep-YYYYMMDD-HHMMSS.db "PRAGMA integrity_check;"
# Expected output: ok
```

### Docker Compose

Use the script with `ARKEEP_DEPLOY_MODE=docker` — it handles `docker exec` and `docker cp`
automatically:

```bash
ARKEEP_DEPLOY_MODE=docker \
ARKEEP_DOCKER_CONTAINER=arkeep-server \
ARKEEP_DB_DSN=/var/lib/arkeep/arkeep.db \
  /usr/local/bin/arkeep-backup
```

Or schedule it in cron:

```bash
cat <<'EOF' | sudo tee /etc/cron.d/arkeep-backup
ARKEEP_DEPLOY_MODE=docker
ARKEEP_DOCKER_CONTAINER=arkeep-server
ARKEEP_DB_DSN=/var/lib/arkeep/arkeep.db
ARKEEP_BACKUP_DIR=/var/backups/arkeep
0 3 * * * root /usr/local/bin/arkeep-backup
EOF
```

Manual one-off (without the script):

```bash
docker exec arkeep-server \
  sqlite3 /var/lib/arkeep/arkeep.db \
  ".backup '/tmp/arkeep-backup.db'"
docker cp arkeep-server:/tmp/arkeep-backup.db ./arkeep-$(date +%Y%m%d-%H%M%S).db
docker exec arkeep-server rm /tmp/arkeep-backup.db
```

---

## Standalone binary / systemd

Default paths when running the server binary directly (adjust to your installation):

| Item | Default path |
|---|---|
| SQLite database | `./arkeep.db` (or whatever `--db-dsn` is set to) |
| Data directory | `./data` (or whatever `--data-dir` is set to) |

### Database backup

```bash
# SQLite — safe to run while the server is running
sqlite3 /var/lib/arkeep/arkeep.db \
  ".backup '/var/backups/arkeep/arkeep-$(date +%Y%m%d-%H%M%S).db'"

sqlite3 /var/backups/arkeep/arkeep-YYYYMMDD-HHMMSS.db "PRAGMA integrity_check;"
```

### Data directory backup

```bash
tar -czf /var/backups/arkeep/arkeep-data-$(date +%Y%m%d-%H%M%S).tar.gz \
  -C /var/lib/arkeep data/
chmod 600 /var/backups/arkeep/arkeep-data-*.tar.gz
```

### Automated backup with the provided script

```bash
sudo cp scripts/backup-arkeep-db.sh /usr/local/bin/arkeep-backup
sudo chmod +x /usr/local/bin/arkeep-backup

# Edit paths at the top to match your installation
sudo nano /usr/local/bin/arkeep-backup

# Schedule daily at 03:00
echo "0 3 * * * root /usr/local/bin/arkeep-backup" | sudo tee /etc/cron.d/arkeep-backup
```

The script defaults to `ARKEEP_DEPLOY_MODE=standalone`. For Docker Compose, set
`ARKEEP_DEPLOY_MODE=docker` (see [Docker Compose](#docker-compose) below).

---

## PostgreSQL

### Using the script (recommended)

Use `ARKEEP_DEPLOY_MODE=postgres` with the provided script. If `pg_dump` is not
installed on the host (e.g. Windows, or a server without the PostgreSQL client),
set `ARKEEP_POSTGRES_CONTAINER` to run `pg_dump` inside the database container:

```bash
# pg_dump available locally
ARKEEP_DEPLOY_MODE=postgres \
ARKEEP_DB_DSN="postgres://arkeep:password@localhost:5432/arkeep" \
ARKEEP_BACKUP_DIR=/var/backups/arkeep \
  /usr/local/bin/arkeep-backup

# pg_dump not installed locally — run via docker exec (Docker Compose or Windows)
ARKEEP_DEPLOY_MODE=postgres \
ARKEEP_DB_DSN="postgres://arkeep:password@localhost:5432/arkeep" \
ARKEEP_POSTGRES_CONTAINER=arkeep-postgres \
ARKEEP_BACKUP_DIR=/var/backups/arkeep \
  /usr/local/bin/arkeep-backup
```

Schedule with cron:

```bash
cat <<'EOF' | sudo tee /etc/cron.d/arkeep-backup
ARKEEP_DEPLOY_MODE=postgres
ARKEEP_DB_DSN=postgres://arkeep:password@localhost:5432/arkeep
ARKEEP_POSTGRES_CONTAINER=arkeep-postgres
ARKEEP_BACKUP_DIR=/var/backups/arkeep
0 3 * * * root /usr/local/bin/arkeep-backup
EOF
```

> **Windows (Git Bash):** the script automatically detects Git Bash (`$OSTYPE=msys`)
> and applies two workarounds: skips `chmod` (no-op on NTFS) and sets
> `MSYS_NO_PATHCONV=1` on `docker` calls to prevent path translation inside containers.

### Manual backup (without the script)

```bash
# Custom format (compressed, most flexible for restore)
pg_dump -Fc -d arkeep -U arkeep -h localhost \
  -f /var/backups/arkeep/arkeep-$(date +%Y%m%d-%H%M%S).dump

# Plain SQL (human-readable, slower restore)
pg_dump -d arkeep -U arkeep -h localhost \
  -f /var/backups/arkeep/arkeep-$(date +%Y%m%d-%H%M%S).sql
```

### Managed databases

If you use a managed PostgreSQL service (AWS RDS, Google Cloud SQL, Supabase, etc.),
enable automated backups in the provider console — this supersedes manual `pg_dump`.
Keep at least 7 days of point-in-time recovery (PITR) enabled.

---

## Data directory

The `--data-dir` directory contains the private CA key and all TLS certificates.
Back it up alongside the database.

```bash
tar -czf /var/backups/arkeep/arkeep-data-$(date +%Y%m%d-%H%M%S).tar.gz \
  -C /var/lib/arkeep data/

# Restrict permissions — this archive contains private keys
chmod 600 /var/backups/arkeep/arkeep-data-*.tar.gz
```

---

## Helm / Kubernetes

The Helm chart stores data in a `PersistentVolumeClaim` mounted at `/var/lib/arkeep`
(configurable via `persistence.mountPath` in `values.yaml`).

### SQLite on a PersistentVolume

```bash
# One-off backup via kubectl exec (server pod must be running)
POD=$(kubectl get pod -l app.kubernetes.io/name=arkeep -o jsonpath='{.items[0].metadata.name}')

kubectl exec "$POD" -- \
  sqlite3 /var/lib/arkeep/arkeep.db \
  ".backup '/var/lib/arkeep/arkeep-$(date +%Y%m%d-%H%M%S).db'"

# Copy the backup file out of the cluster
kubectl cp "$POD:/var/lib/arkeep/arkeep-YYYYMMDD-HHMMSS.db" ./arkeep-backup.db
```

For scheduled backups, use a `CronJob` that runs in the same namespace and mounts
the same PVC:

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: arkeep-db-backup
spec:
  schedule: "0 3 * * *"
  jobTemplate:
    spec:
      template:
        spec:
          securityContext:
            runAsUser: 1000   # the chart's user, owner of the volume
            runAsGroup: 1000
          containers:
            - name: backup
              image: keinos/sqlite3:latest
              command:
                - sh
                - -c
                - |
                  set -e
                  mkdir -p /data/backups
                  sqlite3 /data/arkeep.db ".backup '/data/backups/arkeep-$(date +%Y%m%d-%H%M%S).db'"
                  find /data/backups -name "arkeep-*.db" -mtime +7 -delete
              volumeMounts:
                - name: data
                  mountPath: /data
          restartPolicy: OnFailure
          volumes:
            - name: data
              persistentVolumeClaim:
                claimName: arkeep   # the release name; <release>-arkeep if it does not contain "arkeep"
```

### PostgreSQL (bundled chart)

When `postgresql.enabled=true` the chart deploys PostgreSQL 17 from the official
image (StatefulSet `arkeep-postgresql`). Back it up with `pg_dump` from a
temporary pod of the same major version:

```bash
kubectl run pg-backup --rm -it --restart=Never \
  --image=postgres:17 \
  --env="PGPASSWORD=<your-postgres-password>" \
  -- pg_dump -h arkeep-postgresql -U arkeep -Fc arkeep \
     -f /tmp/arkeep-$(date +%Y%m%d).dump

# Copy out of the pod before it's deleted
kubectl cp pg-backup:/tmp/arkeep-YYYYMMDD.dump ./arkeep-YYYYMMDD.dump
```

For production use, take a `VolumeSnapshot` of the `pgdata-arkeep-postgresql-0`
claim on a schedule, or use a managed PostgreSQL service (`externalPostgresql`)
and let the provider handle PITR.

### Data directory (PVC)

The data directory (CA key + TLS certificates) is on the same PVC as the database.
The `kubectl exec` + `kubectl cp` approach above captures it as part of the same volume.
If you use `VolumeSnapshot`, one snapshot covers both.

```bash
# Explicit tar of the data sub-directory
kubectl exec "$POD" -- \
  tar -czf /var/lib/arkeep/arkeep-data-$(date +%Y%m%d-%H%M%S).tar.gz \
  -C /var/lib/arkeep data/

kubectl cp "$POD:/var/lib/arkeep/arkeep-data-YYYYMMDD-HHMMSS.tar.gz" \
  ./arkeep-data-backup.tar.gz
```

### VolumeSnapshot (recommended for production)

If your storage class supports `VolumeSnapshot`, this is the simplest approach:

```bash
kubectl apply -f - <<EOF
apiVersion: snapshot.storage.k8s.io/v1
kind: VolumeSnapshot
metadata:
  name: arkeep-data-$(date +%Y%m%d-%H%M%S)
spec:
  volumeSnapshotClassName: csi-hostpath-snapclass   # adjust to your cluster
  source:
    persistentVolumeClaimName: arkeep-data          # adjust to your release name
EOF
```

---

## Secret key

The `ARKEEP_SECRET_KEY` is not stored on disk by Arkeep — it is injected via
environment variable at startup. Store it in a password manager or secrets vault
(Vault, AWS Secrets Manager, 1Password, etc.) separately from the database backup.

> If you lose the secret key, all credentials stored in the database
> (destination passwords, SMTP password, webhook secret) become unreadable.
> You would need to re-enter them after recovery.

---

## Suggested RPO and RTO

| Target | Suggested approach |
|---|---|
| **RPO 24 h** | Daily cron backup of database + data directory |
| **RPO 1 h** | PostgreSQL streaming replication or managed PITR |
| **RTO 30 min** | Follow the [Recovery procedure](#recovery-procedure) below with a tested backup |
| **RTO 5 min** | Hot standby with PostgreSQL streaming replication |

---

## Recovery procedure

### Scenario 1 — Server host lost, database intact on another volume

1. Install Arkeep on the new host (same version — check `CHANGELOG.md` for upgrade notes if versions differ).
2. Restore the data directory:
   ```bash
   tar -xzf arkeep-data-YYYYMMDD-HHMMSS.tar.gz -C /var/lib/arkeep/
   ```
3. Point `--db-dsn` at the existing database (SQLite file or PostgreSQL DSN).
4. Set `ARKEEP_SECRET_KEY` to the original value from your secrets vault.
5. Start the server — it will reuse the existing CA and certificates.
6. Agents will reconnect automatically on their next retry cycle (default: within 30 seconds).

### Scenario 2 — Database lost, data directory intact

1. Restore the database from the latest backup:

   **SQLite:**
   ```bash
   # With the server stopped. A write-ahead log left by a server that did not
   # stop cleanly belongs to the old file: SQLite would replay it into the
   # restored one and corrupt it.
   rm -f /var/lib/arkeep/arkeep.db-wal /var/lib/arkeep/arkeep.db-shm /var/lib/arkeep/arkeep.db-journal
   cp /var/backups/arkeep/arkeep-YYYYMMDD-HHMMSS.db /var/lib/arkeep/arkeep.db
   sqlite3 /var/lib/arkeep/arkeep.db "PRAGMA integrity_check;"
   ```

   **PostgreSQL:**
   ```bash
   createdb -U postgres arkeep
   pg_restore -Fc -d arkeep -U postgres arkeep-YYYYMMDD-HHMMSS.dump
   ```

2. Start the server with the original `ARKEEP_SECRET_KEY`.
3. Verify the restored data is consistent at `GET /health/ready` and by logging in.
4. Agents will reconnect automatically — their certificates in `--state-dir` are still valid.

### Scenario 3 — Data directory lost (CA and certificates gone)

This is the most disruptive scenario. Agents cannot reconnect because the CA that
issued their certificates no longer exists.

1. Restore the database from backup.
2. Start the server **without** a data directory — it will generate a new CA on startup.
3. Re-enroll each agent:
   ```bash
   # On each agent machine: delete the certificates from the state directory and restart
   rm -f /var/lib/arkeep-agent/grpc-ca.crt /var/lib/arkeep-agent/grpc-client.crt /var/lib/arkeep-agent/grpc-client.key
   systemctl restart arkeep-agent
   # The agent will re-enroll automatically on startup
   ```
4. Agents that were bound to their old certificate need **Reset identity** on the Agents page.
5. All policies, jobs, and configuration in the database are intact.

### Scenario 4 — Full loss (database + data directory)

1. Restore both the database and the data directory from backup (Scenarios 1+2).
2. If no database backup is available: start fresh. You will need to recreate
   policies, users, and destinations manually.
   - **Your Restic repositories are unaffected** — backup data is on the destinations
     you configured and accessible directly via the `restic` CLI at any time.

---

## Verifying backups

Never assume a backup is valid without testing it. Run this check weekly or after
every backup:

```bash
# SQLite
sqlite3 /var/backups/arkeep/arkeep-latest.db "PRAGMA integrity_check;"

# PostgreSQL — restore to a temporary database
createdb -U postgres arkeep_verify
pg_restore -Fc -d arkeep_verify -U postgres arkeep-latest.dump
psql -U postgres -d arkeep_verify -c "SELECT COUNT(*) FROM users;"
dropdb -U postgres arkeep_verify
```

---

## Checklist before upgrading

- [ ] Back up the database (`scripts/backup-arkeep-db.sh` or `pg_dump`)
- [ ] Back up the data directory (`tar -czf ...`)
- [ ] Note the current version (`GET /api/v1/version` or `arkeep-server version`)
- [ ] Pull the new image / binary
- [ ] Restart the server and verify `GET /health/ready` returns healthy

## Rolling back an upgrade

An older server refuses to start on a database a newer one has migrated: it
does not know the newer schema version. Rolling back the binary or image is
therefore not enough. Either:

1. Restore the database backup taken before the upgrade (the checklist
   above), then start the older version; anything written since the upgrade
   is lost. Or
2. Undo the newer migrations by hand, with the server stopped, and set the
   recorded version back. The migrations of this fork are recorded in
   schema_migrations_sk, those of upstream Arkeep in schema_migrations. For
   the server self-backup (fork migration 6, back to 5), on SQLite:

   ```bash
   sqlite3 /var/lib/arkeep/arkeep.db <<'SQL'
   ALTER TABLE users DROP COLUMN two_factor_disabled_at;
   ALTER TABLE agents DROP COLUMN server_backup_available;
   UPDATE schema_migrations_sk SET version = 5, dirty = 0;
   SQL
   ```

   On PostgreSQL the same statements through `psql`, with `dirty = false`.
   The self-backup settings, archive keys and kit record stay in the
   settings table, unused by the older version; snapshot records the
   migration removed are not brought back (a snapshot sync finds them).

A database of the fork releases before sk/release-7 numbered both in one
line, up to 61. The first start of a newer server moves it to the two tables
in one transaction (61 becomes upstream 54 and fork 6); those older releases
cannot open it afterwards, so go back to them with option 1 only. The same holds for going back from
sk/release-9 or newer to sk/release-7 or sk/release-8: those had the rolling
check in the fork's migrations, newer ones have it in upstream's.

Take a fresh backup before either, so the rollback itself can be undone.
