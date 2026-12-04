// Package recoverykit builds the break-glass recovery kit (ADR 0033): one
// passphrase-encrypted file with everything needed to open every backup
// repository with plain restic, and to restore the Arkeep server itself from
// its self-backup, without a running Arkeep.
//
// The kit holds the repository passwords and the server key, the crown jewels
// of the installation. It never holds the storage credentials themselves
// (access keys, SSH keys): only the names of the variables restic needs, so a
// kit alone opens nothing.
package recoverykit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// Kit is the content of a recovery kit, before it is rendered and encrypted.
type Kit struct {
	GeneratedAt   time.Time `json:"generated_at"`
	GeneratedBy   string    `json:"generated_by"`
	ServerVersion string    `json:"server_version"`
	SecretKey     string    `json:"secret_key"`
	// ArchiveKeys is the age identity file that decrypts every server
	// self-backup archive: all keys of the keyring, oldest first.
	ArchiveKeys  string        `json:"archive_keys"`
	SelfBackup   *SelfBackup   `json:"self_backup"`
	Destinations []Destination `json:"destinations"`
}

// SelfBackup says where the server's own backups are.
type SelfBackup struct {
	Enabled         bool      `json:"enabled"`
	DestinationID   uuid.UUID `json:"destination_id"`
	DestinationName string    `json:"destination_name"`
	Driver          string    `json:"driver"`
	Tag             string    `json:"tag"`
	Filename        string    `json:"filename"`
}

// Destination is one repository and how to open it with plain restic.
type Destination struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Type         string    `json:"type"`
	Enabled      bool      `json:"enabled"`
	Repository   string    `json:"repository"`
	RepoPassword string    `json:"repo_password"`
	// Env holds the variables restic needs whose values are not secret
	// (a region, an SFTP host), with their values.
	Env map[string]string `json:"env"`
	// CredentialEnv names the variables that carry storage credentials. Their
	// values are deliberately not in the kit.
	CredentialEnv []string `json:"credential_env"`
	Notes         []string `json:"notes"`
}

// secretEnv lists the backend variables whose values are credentials. Every
// other variable destutil.BuildEnv produces is configuration.
var secretEnv = []string{
	"AWS_ACCESS_KEY_ID",
	"AWS_SECRET_ACCESS_KEY",
	"RESTIC_REST_USERNAME",
	"RESTIC_REST_PASSWORD",
	"RCLONE_CONFIG_ARKEEPSFTP_KEY_PEM",
	"RCLONE_CONFIG_ARKEEPSFTP_PASS",
}

// credentialNames are the credential variables each type can need, listed
// even when the destination has none stored, so the reader knows what to set.
var credentialNames = map[string][]string{
	"s3":   {"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"},
	"rest": {"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD"},
	"sftp": {"RCLONE_CONFIG_ARKEEPSFTP_KEY_PEM or RCLONE_CONFIG_ARKEEPSFTP_PASS"},
}

// Source is what Build reads.
type Source struct {
	Destinations repositories.DestinationRepository
	Settings     repositories.SettingsRepository
	SecretKey    string
	Version      string
	Driver       string
}

// Build collects the kit from the database. now and generatedBy are recorded
// in it.
func Build(ctx context.Context, src Source, generatedBy string, now time.Time) (Kit, error) {
	k := Kit{
		GeneratedAt:   now.UTC().Truncate(time.Second),
		GeneratedBy:   generatedBy,
		ServerVersion: src.Version,
		SecretKey:     src.SecretKey,
	}

	dests, err := listDestinations(ctx, src.Destinations)
	if err != nil {
		return Kit{}, err
	}
	for i := range dests {
		d := &dests[i]
		policies, err := src.Destinations.ListPoliciesByDestination(ctx, d.ID)
		if err != nil {
			return Kit{}, fmt.Errorf("recoverykit: policies of destination %s: %w", d.ID, err)
		}
		k.Destinations = append(k.Destinations, describe(d, destutil.RepoPassword(d, policies)))
	}
	sort.Slice(k.Destinations, func(i, j int) bool {
		return strings.ToLower(k.Destinations[i].Name) < strings.ToLower(k.Destinations[j].Name)
	})

	cfg, _, err := selfbackup.LoadSettings(ctx, src.Settings)
	if err != nil {
		return Kit{}, err
	}
	keys, err := selfbackup.LoadKeyring(ctx, src.Settings)
	if err != nil {
		return Kit{}, err
	}
	k.ArchiveKeys = keys.IdentityFile()
	if cfg.DestinationID != nil {
		sb := &SelfBackup{
			Enabled:       cfg.Enabled,
			DestinationID: *cfg.DestinationID,
			Driver:        src.Driver,
			Tag:           selfbackup.SnapshotTag,
			Filename:      selfbackup.ArchiveFilename,
		}
		if sb.Driver == "" {
			sb.Driver = selfbackup.DriverSQLite
		}
		for _, d := range k.Destinations {
			if d.ID == sb.DestinationID {
				sb.DestinationName = d.Name
			}
		}
		k.SelfBackup = sb
	}
	return k, nil
}

func listDestinations(ctx context.Context, repo repositories.DestinationRepository) ([]db.Destination, error) {
	const page = 200
	var all []db.Destination
	for offset := 0; ; offset += page {
		batch, _, err := repo.List(ctx, repositories.ListOptions{Limit: page, Offset: offset})
		if err != nil {
			return nil, fmt.Errorf("recoverykit: list destinations: %w", err)
		}
		all = append(all, batch...)
		if len(batch) < page {
			return all, nil
		}
	}
}

// describe turns a destination into its kit entry.
func describe(d *db.Destination, password string) Destination {
	out := Destination{
		ID:           d.ID,
		Name:         d.Name,
		Type:         d.Type,
		Enabled:      d.Enabled,
		Repository:   destutil.BuildRepoURL(d),
		RepoPassword: password,
		Env:          map[string]string{},
	}
	if repo, ok := withoutURLUser(out.Repository); ok {
		out.Repository = repo
		out.Notes = append(out.Notes, "The repository URL had a user and password in it: they are not in this kit. Add them back from your vault (rest:https://USER:PASSWORD@host/path).")
	}
	creds := map[string]bool{}
	for _, name := range credentialNames[d.Type] {
		creds[name] = true
	}
	for name, value := range destutil.BuildEnv(d) {
		switch {
		case slices.Contains(secretEnv, name):
			if d.Type != "sftp" {
				creds[name] = true
			}
		case name == destutil.SFTPKnownHostsEnv:
			out.Notes = append(out.Notes, "The SFTP host key is pinned in Arkeep; check the server's key with ssh-keyscan before trusting it.")
		default:
			out.Env[name] = value
		}
	}
	for name := range creds {
		out.CredentialEnv = append(out.CredentialEnv, name)
	}
	sort.Strings(out.CredentialEnv)

	switch d.Type {
	case "local":
		out.Notes = append(out.Notes, "The path is on the host of the agent that wrote the backups (or a disk mounted there).")
	case "sftp":
		out.Notes = append(out.Notes,
			"Arkeep reaches SFTP through rclone: plain restic needs rclone on PATH and the RCLONE_CONFIG_ARKEEPSFTP_* variables.",
			"RCLONE_CONFIG_ARKEEPSFTP_PASS takes a password obscured with `rclone obscure`; or use restic's own backend instead: -r sftp:USER@HOST:PATH with an SSH key.")
	case "rclone":
		out.Notes = append(out.Notes, "Needs rclone on PATH with this remote configured in rclone.conf, as on the agent.")
	}
	if password == "" {
		out.Notes = append(out.Notes, "Arkeep does not know this repository's password: no policy writes here and it was not imported.")
	}
	if out.Repository == "" {
		out.Notes = append(out.Notes, "The destination is not fully configured: no repository location could be derived.")
	}
	return out
}

// withoutURLUser removes the user and password from a rest: repository URL,
// reporting whether there were any. They are storage credentials, which the
// kit never holds.
func withoutURLUser(repo string) (string, bool) {
	rest, ok := strings.CutPrefix(repo, "rest:")
	if !ok {
		return repo, false
	}
	u, err := url.Parse(rest)
	if err != nil {
		// An unparsable URL may still carry them: keep only what is after
		// the last @ of the authority.
		scheme, after, found := strings.Cut(rest, "://")
		if !found {
			return repo, false
		}
		host, path, _ := strings.Cut(after, "/")
		at := strings.LastIndex(host, "@")
		if at < 0 {
			return repo, false
		}
		return "rest:" + scheme + "://" + host[at+1:] + "/" + path, true
	}
	if u.User == nil {
		return repo, false
	}
	u.User = nil
	return "rest:" + u.String(), true
}

// Fingerprint identifies what a kit must contain: the server key, the archive
// keys and every
// destination's repository, password and variable names. When the current
// fingerprint differs from the one recorded at the last export, the kit is
// out of date. It is a SHA-256 over secrets, so it is stored encrypted like
// every setting.
func Fingerprint(k Kit) string {
	type entry struct {
		ID, Type, Repository, Password string
		Env                            map[string]string
		Credentials                    []string
	}
	v := struct {
		SecretKey    string
		ArchiveKeys  string
		SelfBackup   string
		Destinations []entry
	}{SecretKey: k.SecretKey, ArchiveKeys: k.ArchiveKeys}
	if k.SelfBackup != nil {
		v.SelfBackup = k.SelfBackup.DestinationID.String() + "/" + k.SelfBackup.Driver
	}
	for _, d := range k.Destinations {
		v.Destinations = append(v.Destinations, entry{d.ID.String(), d.Type, d.Repository, d.RepoPassword, d.Env, d.CredentialEnv})
	}
	sort.Slice(v.Destinations, func(i, j int) bool { return v.Destinations[i].ID < v.Destinations[j].ID })
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
