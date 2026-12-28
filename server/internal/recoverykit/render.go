package recoverykit

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// shellQuote quotes s for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Render writes the kit as a Markdown document: instructions first, then a
// section per repository, then the same data as JSON for scripts.
func Render(k Kit) []byte {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# Arkeep recovery kit\n\n")
	w("Generated %s by %s (Arkeep server %s).\n\n", k.GeneratedAt.Format("2006-01-02 15:04 UTC"), k.GeneratedBy, k.ServerVersion)
	w("This document opens every backup repository below with plain restic (https://restic.net),\n")
	w("without Arkeep. Keep it offline, away from the backups themselves. It does not contain the\n")
	w("storage credentials (access keys, SSH keys): get those from your storage provider or vault.\n")
	w("A kit generated before a destination or password changed is out of date: Arkeep says so on\n")
	w("its Server Backup settings page.\n\n")

	w("## 1. Server key\n\n")
	w("Start a restored server with exactly this key. Without it the restored database cannot\n")
	w("decrypt any stored credential.\n\n")
	w("```\nARKEEP_SECRET_KEY=%s\n```\n\n", shellQuote(k.SecretKey))

	w("## 2. Restore the Arkeep server\n\n")
	renderSelfBackup(&b, k)

	w("## 3. Repositories\n\n")
	if len(k.Destinations) == 0 {
		w("No destinations are configured.\n\n")
	}
	for _, d := range k.Destinations {
		renderDestination(&b, d)
	}

	w("## 4. Machine-readable copy\n\n")
	data, _ := json.MarshalIndent(k, "", "  ")
	w("```json\n%s\n```\n", data)
	return []byte(b.String())
}

func renderSelfBackup(b *strings.Builder, k Kit) {
	w := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	sb := k.SelfBackup
	if sb == nil {
		w("The server self-backup is not configured. Restore the database from your own backup of it\n")
		w("(docs/operations/backup-recovery.md), then start the server with the key above.\n\n")
		return
	}
	if !sb.Enabled {
		w("The server self-backup is configured but disabled: the newest copy may be old.\n\n")
	}
	name := sb.DestinationName
	if name == "" {
		name = sb.DestinationID.String() + " (no longer exists)"
	}
	w("The server backs up its database (%s) and its data directory (the CA that signed the agents)\n", sb.Driver)
	w("to the repository of destination **%s**, as snapshots tagged `%s`. Each archive is encrypted\n", name, sb.Tag)
	w("with age before it leaves the server: the repository password alone does not open it, the\n")
	w("archive keys below do. You need `restic` and `age` (https://age-encryption.org). On a new host:\n\n")
	w("1. Install the same Arkeep server version, and do not start it yet.\n")
	w("2. Save the archive keys to a file only you can read. They are all the keys the server has\n")
	w("   used, so this kit opens every self-backup still in the repository.\n\n")
	if k.ArchiveKeys == "" {
		w("   (No archive key existed when this kit was exported: no self-backup had run yet.)\n\n")
	} else {
		w("```sh\numask 077\ncat > arkeep-server-keys.txt <<'KEYS'\n%sKEYS\n```\n\n", k.ArchiveKeys)
	}
	w("3. Set the repository variables from that destination's section below, then run this block.\n")
	w("   It stops at the first error, and removes the encrypted and the decrypted archive however it\n")
	w("   ends (the decrypted one holds the CA key):\n\n")
	w("```sh\n(\nset -eu\numask 077\n")
	w("trap 'rm -f arkeep-server.tar.age arkeep-server.tar' EXIT\n")
	w("restic snapshots --tag %s\n", sb.Tag)
	w("restic dump --tag %s latest /%s > arkeep-server.tar.age\n", sb.Tag, sb.Filename)
	w("age -d -i arkeep-server-keys.txt -o arkeep-server.tar arkeep-server.tar.age\n")
	w("mkdir arkeep-restore\n")
	w("tar -x -f arkeep-server.tar -C arkeep-restore\n")
	w("cat arkeep-restore/arkeep-server/MANIFEST.json\n)\n```\n\n")
	w("4. Put the files back. Stop the server first if it is running. The data directory keeps the\n")
	w("   agents' trust: they reconnect with their existing certificates. Set OWNER to the user the\n")
	w("   server runs as: `arkeep:arkeep` for a package install, `100:101` for the Docker image. As\n")
	w("   root, everything copied and every directory created comes out owned by root, so the block\n")
	w("   gives the data directory and the directory around it")
	if sb.Driver != "postgres" {
		w(" (SQLite writes its journal next to the database file)")
	}
	w(" to OWNER.\n   Run as that user instead and the block skips the `chown`. Keep the files in a directory of their own.\n\n")
	w("```sh\n(\nset -eu\n")
	w("DATA=/var/lib/arkeep/data            # the server's --data-dir\n")
	if sb.Driver != "postgres" {
		w("DB=/var/lib/arkeep/arkeep.db         # the server's --db-dsn\n")
	}
	w("OWNER=arkeep:arkeep                  # 100:101 for the Docker image\n")
	if sb.Driver == "postgres" {
		w("PGDB=arkeep                          # the database name in --db-dsn: absent, or empty\n")
		w("APP_ROLE=arkeep                      # the role in --db-dsn, which will own every object\n")
		w("PG=\"sudo -u postgres\"                # runs a client as a database superuser\n")
		w("DIR=$(dirname \"$DATA\")\n")
	} else {
		w("DIR=$(dirname \"$DB\")\n")
	}
	w("case \"$DIR\" in /|/var|/var/lib|/usr|/usr/local|/etc|/opt|/srv|/home) echo \"put the server's files in a directory of their own, not $DIR\" >&2; exit 1;; esac\n")
	w("mkdir -p \"$DATA\" \"$DIR\"\n")
	w("cp -a arkeep-restore/arkeep-server/data/. \"$DATA\"/\n")
	if sb.Driver == "postgres" {
		w("# tables, partitioned tables, views, materialized views and foreign tables outside the system schemas; large objects are not counted (the server keeps none)\n")
		w("N=$($PG psql -XtAq -d \"$PGDB\" -c \"SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'\" 2>/dev/null || true)\n")
		w("case \"$N\" in\n")
		w("  '') ;;                                   # no such database yet\n")
		w("  0) $PG dropdb \"$PGDB\" ;;                 # empty, as docker-compose.postgres.yml creates it\n")
		w("  *) echo \"database $PGDB already holds $N tables or views: restore into an empty one\" >&2\n")
		w("     echo \"if they are only the schema a briefly started server created, drop it by hand ($PG dropdb $PGDB) and run this again\" >&2; exit 1 ;;\n")
		w("esac\n")
		w("$PG createdb -O \"$APP_ROLE\" \"$PGDB\"\n")
		w("$PG pg_restore --no-owner --role=\"$APP_ROLE\" --dbname \"$PGDB\" < arkeep-restore/arkeep-server/arkeep.pgdump\n")
	} else {
		w("# leftovers of a database that was not closed cleanly: SQLite would replay them into the restored file\n")
		w("rm -f \"$DB-wal\" \"$DB-shm\" \"$DB-journal\"\n")
		w("cp arkeep-restore/arkeep-server/arkeep.db \"$DB\"\n")
	}
	w("chmod 700 \"$DATA\"/grpc\n")
	w("if [ \"$(id -u)\" = 0 ]; then\n")
	w("  chown -R \"$OWNER\" \"$DATA\"\n")
	if sb.Driver == "postgres" {
		w("  chown \"$OWNER\" \"$DIR\"\n")
	} else {
		w("  chown \"$OWNER\" \"$DIR\" \"$DB\"\n")
	}
	w("fi\n)\n")
	w("rm -rf arkeep-restore arkeep-server-keys.txt   # they hold the CA key and the archive keys\n```\n\n")
	if sb.Driver == "postgres" {
		w("   An empty database of that name (the shipped docker-compose.postgres.yml creates one) is\n")
		w("   dropped and created again for APP_ROLE; one that holds tables stops the block.\n")
		w("   `--no-owner --role` makes every restored object belong to APP_ROLE; restored as the\n")
		w("   superuser without them, the server would get permission denied on its own tables. With\n")
		w("   PostgreSQL in a container, run both clients there: `PG=\"docker exec -i -e PGUSER=<superuser>\n")
		w("   <postgres container>\"` (the dump is read from standard input, so it stays on the host).\n\n")
	}
	w("   **In a container (Docker, Compose, Swarm):** stop the server first\n")
	w("   (`docker service scale <service>=0`, or `docker stop <container>`). If its volume was removed,\n")
	w("   create it again (`docker volume create <volume>`). Run the block on the host with\n")
	w("   OWNER=100:101 and DATA")
	if sb.Driver != "postgres" {
		w(" and\n   DB")
	}
	w(" under the host path of the volume or bind mount mounted at /var/lib/arkeep: for a named\n")
	w("   volume, `docker volume inspect <volume> -f '{{.Mountpoint}}'` gives it. Then start the\n")
	w("   server again (`docker service scale <service>=1`, or `docker start <container>`). On NFS with\n")
	w("   root_squash, root cannot chown: run the block on the NFS server, or as uid 100.\n\n")
	w("5. Start the server with `ARKEEP_SECRET_KEY` from section 1 and the same `--data-dir` and\n")
	w("   `--db-dsn`, then log in. `ARKEEP_AGENT_SECRET` is not in this kit: the server needs one to\n")
	w("   start and new agents enroll with it, but agents already enrolled reconnect with their\n")
	w("   certificates, so any value works for them. (Installs that use an external TLS certificate or\n")
	w("   insecure mode authenticate agents with that secret on every call and need the original one;\n")
	w("   the self-backup does not run on those.)\n")
	w("6. Expect one interrupted server backup job in the job list: the one that made this archive,\n")
	w("   which was still running when its database was copied. The backups made since are in the\n")
	w("   repositories; Arkeep finds their snapshots at the next snapshot sync.\n\n")
}

func renderDestination(b *strings.Builder, d Destination) {
	w := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	state := ""
	if !d.Enabled {
		state = ", disabled"
	}
	w("### %s (%s%s)\n\n", d.Name, d.Type, state)
	w("- Destination ID: `%s`\n", d.ID)
	w("- Repository: `%s`\n", d.Repository)
	if d.RepoPassword != "" {
		w("- Repository password: `%s`\n", d.RepoPassword)
	} else {
		w("- Repository password: unknown\n")
	}
	if len(d.CredentialEnv) > 0 {
		w("- Credentials to set yourself (not in this kit): %s\n", strings.Join(d.CredentialEnv, ", "))
	}
	for _, n := range d.Notes {
		w("- %s\n", n)
	}
	w("\n```sh\n")
	w("export RESTIC_REPOSITORY=%s\n", shellQuote(d.Repository))
	if d.RepoPassword != "" {
		w("export RESTIC_PASSWORD=%s\n", shellQuote(d.RepoPassword))
	}
	names := make([]string, 0, len(d.Env))
	for name := range d.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w("export %s=%s\n", name, shellQuote(d.Env[name]))
	}
	for _, name := range d.CredentialEnv {
		if !strings.Contains(name, " ") {
			w("export %s=...   # from your provider\n", name)
		}
	}
	w("restic snapshots\n")
	w("restic restore latest --target ./restore            # or a snapshot ID; add --include /path for part of it\n")
	w("restic dump latest /path/to/file > file             # a single file to stdout\n")
	w("```\n\n")
}
