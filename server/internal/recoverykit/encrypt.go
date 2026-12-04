package recoverykit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// Passphrase rules. age's scrypt recipient stretches the passphrase, but a
// kit file may sit in a mailbox or a drawer for years, so a short one is
// refused outright.
const (
	MinPassphraseLength   = 16
	MinPassphraseDistinct = 8
)

// ErrWeakPassphrase is returned by ValidatePassphrase.
var ErrWeakPassphrase = errors.New("recoverykit: passphrase too weak")

// ValidatePassphrase enforces the minimum strength: at least
// MinPassphraseLength characters, of which at least MinPassphraseDistinct are
// different, so "aaaaaaaaaaaaaaaa" and "abababababababab" are refused.
func ValidatePassphrase(p string) error {
	if utf8.RuneCountInString(p) < MinPassphraseLength {
		return fmt.Errorf("%w: at least %d characters", ErrWeakPassphrase, MinPassphraseLength)
	}
	distinct := map[rune]bool{}
	for _, r := range p {
		distinct[r] = true
	}
	if len(distinct) < MinPassphraseDistinct {
		return fmt.Errorf("%w: at least %d different characters", ErrWeakPassphrase, MinPassphraseDistinct)
	}
	if strings.TrimSpace(p) != p {
		return fmt.Errorf("%w: no leading or trailing spaces", ErrWeakPassphrase)
	}
	return nil
}

// testWorkFactor, when set, lowers the scrypt work factor so tests do not
// spend seconds per encryption. Production keeps age's default.
var testWorkFactor int

// BeginMarker opens the armored age block in a kit file.
const BeginMarker = "-----BEGIN AGE ENCRYPTED FILE-----"

// header is the plain text before the encrypted block. It names nothing about
// the installation: only what the file is and how to open it.
func header(generatedAt time.Time) string {
	return fmt.Sprintf(`Arkeep recovery kit, generated %s.

This file is encrypted with age (https://age-encryption.org) using the
passphrase chosen when it was exported. To read it, install age (or rage,
any implementation of the age v1 format) and run:

  sed -n '/^%s$/,$p' THIS_FILE | age -d > arkeep-recovery-kit.md

age asks for the passphrase. The result is a Markdown document; keep the
decrypted copy only as long as you need it.

`, generatedAt.UTC().Format("2006-01-02 15:04 UTC"), BeginMarker)
}

// Encrypt wraps plaintext for an age scrypt recipient with ASCII armor, after
// the plain-text header.
func Encrypt(plaintext []byte, passphrase string, generatedAt time.Time) ([]byte, error) {
	if err := ValidatePassphrase(passphrase); err != nil {
		return nil, err
	}
	r, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return nil, fmt.Errorf("recoverykit: %w", err)
	}
	if testWorkFactor > 0 {
		r.SetWorkFactor(testWorkFactor)
	}
	var out bytes.Buffer
	out.WriteString(header(generatedAt))
	aw := armor.NewWriter(&out)
	ew, err := age.Encrypt(aw, r)
	if err != nil {
		return nil, fmt.Errorf("recoverykit: encrypt: %w", err)
	}
	if _, err := ew.Write(plaintext); err != nil {
		return nil, fmt.Errorf("recoverykit: encrypt: %w", err)
	}
	if err := ew.Close(); err != nil {
		return nil, fmt.Errorf("recoverykit: encrypt: %w", err)
	}
	if err := aw.Close(); err != nil {
		return nil, fmt.Errorf("recoverykit: armor: %w", err)
	}
	return out.Bytes(), nil
}

// Decrypt opens a kit file produced by Encrypt. The server never needs it;
// it exists so tests and tooling prove the file round-trips.
func Decrypt(file []byte, passphrase string) ([]byte, error) {
	// The marker also appears inside the header's sed command, so look for it
	// as a line of its own.
	i := bytes.Index(file, []byte("\n"+BeginMarker+"\n"))
	if i < 0 {
		return nil, errors.New("recoverykit: no age block in the file")
	}
	i++
	id, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, fmt.Errorf("recoverykit: %w", err)
	}
	r, err := age.Decrypt(armor.NewReader(bytes.NewReader(file[i:])), id)
	if err != nil {
		return nil, fmt.Errorf("recoverykit: decrypt: %w", err)
	}
	return io.ReadAll(r)
}
