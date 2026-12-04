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
	w("The server backs up its database (%s) and its data directory (the CA that signed the agents) to\n", sb.Driver)
	w("the repository of destination **%s**, as snapshots tagged `%s`. On a new host:\n\n", name, sb.Tag)
	w("1. Install the same Arkeep server version, and do not start it yet.\n")
	w("2. Set the repository variables from that destination's section below, then:\n\n")
	w("```sh\nrestic snapshots --tag %s\nmkdir arkeep-restore\nrestic dump --tag %s latest /%s | tar -x -C arkeep-restore\ncat arkeep-restore/arkeep-server/MANIFEST.json\n```\n\n", sb.Tag, sb.Tag, sb.Filename)
	w("3. Put the files back. The data directory keeps the agents' trust: they reconnect with\n")
	w("   their existing certificates.\n\n")
	w("```sh\ncp -a arkeep-restore/arkeep-server/data/. /var/lib/arkeep/data/   # the server's --data-dir\n")
	if sb.Driver == "postgres" {
		w("createdb arkeep   # an empty database\npg_restore --no-owner --dbname arkeep arkeep-restore/arkeep-server/arkeep.pgdump\n")
	} else {
		w("cp arkeep-restore/arkeep-server/arkeep.db /var/lib/arkeep/arkeep.db   # the server's --db-dsn\n")
	}
	w("```\n\n")
	w("4. Start the server with `ARKEEP_SECRET_KEY` from section 1 and the same `--data-dir` and\n")
	w("   `--db-dsn`, then log in. The backups made since the self-backup are in the repositories;\n")
	w("   Arkeep finds their snapshots at the next snapshot sync.\n\n")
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
