package selfbackup

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"filippo.io/age"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// KeyIdentities holds the age X25519 identities the archive is encrypted to
// (ADR 0033), as an age identity file. It is an encrypted setting like every
// other: readable with ARKEEP_SECRET_KEY, never by an agent. The newest
// identity encrypts new archives; older ones are kept so that every archive
// still in a repository stays readable with the newest recovery kit, which
// carries all of them.
const KeyIdentities = "self_backup.identities"

// ErrNoKey is returned when the archive is asked for before a key exists.
var ErrNoKey = errors.New("selfbackup: no archive encryption key: enable the self-backup first")

// MaxKeys caps the keyring. Every recovery kit carries every key, so keys
// that are no longer needed should be retired (RetireKey) rather than pile
// up; a rotation beyond the cap is refused until one is.
const MaxKeys = 10

// ErrTooManyKeys is returned by RotateKey at MaxKeys.
var ErrTooManyKeys = fmt.Errorf("selfbackup: there are already %d archive keys: retire one that no snapshot uses before adding another", MaxKeys)

// ErrKeyNotFound is returned for an unknown fingerprint.
var ErrKeyNotFound = errors.New("selfbackup: no archive key has this fingerprint")

// ErrCurrentKey is returned when retiring the key new archives use.
var ErrCurrentKey = errors.New("selfbackup: the newest archive key encrypts every new self-backup: rotate the key first, then retire this one")

// Fingerprint identifies an archive key without revealing it: the first 16
// hexadecimal digits of the SHA-256 of its public key (the age recipient).
// Each self-backup snapshot carries it as the tag KeyTagPrefix+Fingerprint.
func Fingerprint(r *age.X25519Recipient) string {
	sum := sha256.Sum256([]byte(r.String()))
	return hex.EncodeToString(sum[:8])
}

// Fingerprint of the key.
func (k Key) Fingerprint() string { return Fingerprint(k.Identity.Recipient()) }

// Find returns the key with the fingerprint fp.
func (k Keyring) Find(fp string) (Key, bool) {
	for _, key := range k {
		if key.Fingerprint() == fp {
			return key, true
		}
	}
	return Key{}, false
}

// Key is one identity of the keyring.
type Key struct {
	CreatedAt time.Time
	Identity  *age.X25519Identity
}

// Keyring is the list of identities, oldest first.
type Keyring []Key

// Current is the identity new archives are encrypted to, nil when there is
// none.
func (k Keyring) Current() *age.X25519Identity {
	if len(k) == 0 {
		return nil
	}
	return k[len(k)-1].Identity
}

// IdentityFile renders the keyring in the age identity file format, which
// `age -d -i FILE` reads: comment lines, then one AGE-SECRET-KEY per line.
// It is what the recovery kit tells the reader to save.
func (k Keyring) IdentityFile() string {
	var b strings.Builder
	for _, key := range k {
		fmt.Fprintf(&b, "# created: %s\n# public key: %s\n# fingerprint: %s\n%s\n",
			key.CreatedAt.UTC().Format(time.RFC3339), key.Identity.Recipient(), key.Fingerprint(), key.Identity)
	}
	return b.String()
}

// parseKeyring reads what IdentityFile wrote.
func parseKeyring(s string) (Keyring, error) {
	var out Keyring
	var created time.Time
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "# created: "):
			created, _ = time.Parse(time.RFC3339, strings.TrimPrefix(line, "# created: "))
		case strings.HasPrefix(line, "#"):
		default:
			id, err := age.ParseX25519Identity(line)
			if err != nil {
				return nil, fmt.Errorf("selfbackup: stored archive key is unreadable: %w", err)
			}
			out = append(out, Key{CreatedAt: created, Identity: id})
			created = time.Time{}
		}
	}
	return out, sc.Err()
}

// LoadKeyring reads the stored identities. An empty keyring is not an error.
func LoadKeyring(ctx context.Context, repo repositories.SettingsRepository) (Keyring, error) {
	s, err := repo.Get(ctx, KeyIdentities)
	if errors.Is(err, repositories.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("selfbackup: load archive keys: %w", err)
	}
	return parseKeyring(string(s.Value))
}

// keyMu serialises the read-modify-write of the keyring: two concurrent
// "ensure" calls must not each create a first key and lose one.
var keyMu sync.Mutex

// EnsureKey creates the first identity when none exists, and returns the
// keyring.
func EnsureKey(ctx context.Context, repo repositories.SettingsRepository, now time.Time) (Keyring, error) {
	keyMu.Lock()
	defer keyMu.Unlock()
	k, err := LoadKeyring(ctx, repo)
	if err != nil || len(k) > 0 {
		return k, err
	}
	return addKey(ctx, repo, k, now)
}

// RotateKey adds a new identity that encrypts every archive from now on. The
// old ones stay: archives already in the repositories were encrypted to them.
// It is refused at MaxKeys.
func RotateKey(ctx context.Context, repo repositories.SettingsRepository, now time.Time) (Keyring, error) {
	keyMu.Lock()
	defer keyMu.Unlock()
	k, err := LoadKeyring(ctx, repo)
	if err != nil {
		return nil, err
	}
	if len(k) >= MaxKeys {
		return nil, ErrTooManyKeys
	}
	return addKey(ctx, repo, k, now)
}

// removeKey deletes the key with fingerprint fp from the stored keyring,
// unless it is the newest. check runs under the keyring lock, with the key,
// and can refuse the removal by returning an error; the service uses it to
// make sure no snapshot still needs the key.
func removeKey(ctx context.Context, repo repositories.SettingsRepository, fp string, check func(Keyring) error) (Keyring, error) {
	keyMu.Lock()
	defer keyMu.Unlock()
	k, err := LoadKeyring(ctx, repo)
	if err != nil {
		return nil, err
	}
	idx := -1
	for i, key := range k {
		if key.Fingerprint() == fp {
			idx = i
		}
	}
	switch {
	case idx < 0:
		return nil, ErrKeyNotFound
	case idx == len(k)-1:
		return nil, ErrCurrentKey
	}
	if err := check(k); err != nil {
		return nil, err
	}
	out := append(append(Keyring{}, k[:idx]...), k[idx+1:]...)
	if err := repo.Set(ctx, KeyIdentities, db.EncryptedString(out.IdentityFile())); err != nil {
		return nil, fmt.Errorf("selfbackup: save archive keys: %w", err)
	}
	return out, nil
}

func addKey(ctx context.Context, repo repositories.SettingsRepository, k Keyring, now time.Time) (Keyring, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, fmt.Errorf("selfbackup: generate archive key: %w", err)
	}
	k = append(k, Key{CreatedAt: now.UTC().Truncate(time.Second), Identity: id})
	if err := repo.Set(ctx, KeyIdentities, db.EncryptedString(k.IdentityFile())); err != nil {
		return nil, fmt.Errorf("selfbackup: save archive key: %w", err)
	}
	return k, nil
}
