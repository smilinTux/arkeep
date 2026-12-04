package recoverykit

import (
	"context"
	"fmt"
	"time"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// Setting keys for the last export. The kit itself is never stored.
const (
	keyPrefix      = "recovery_kit."
	KeyGeneratedAt = keyPrefix + "generated_at"
	KeyGeneratedBy = keyPrefix + "generated_by"
	KeyFingerprint = keyPrefix + "fingerprint"
)

// Status is what the settings page shows about the recovery kit.
type Status struct {
	Generated   bool       `json:"generated"`
	GeneratedAt *time.Time `json:"generated_at,omitempty"`
	GeneratedBy string     `json:"generated_by,omitempty"`
	// Stale is true when a destination, a repository password, the
	// self-backup destination or the server key changed after the last
	// export: the kit on paper no longer opens everything.
	Stale bool `json:"stale"`
}

// Export builds, renders and encrypts a kit, then records the export. It
// returns the file and its suggested name. The passphrase is checked before
// anything is read from the database.
func Export(ctx context.Context, src Source, generatedBy, passphrase string, now time.Time) ([]byte, string, error) {
	if err := ValidatePassphrase(passphrase); err != nil {
		return nil, "", err
	}
	k, err := Build(ctx, src, generatedBy, now)
	if err != nil {
		return nil, "", err
	}
	file, err := Encrypt(Render(k), passphrase, k.GeneratedAt)
	if err != nil {
		return nil, "", err
	}
	if err := record(ctx, src.Settings, k); err != nil {
		return nil, "", err
	}
	return file, "arkeep-recovery-kit-" + k.GeneratedAt.Format("2006-01-02") + ".txt", nil
}

func record(ctx context.Context, repo repositories.SettingsRepository, k Kit) error {
	for key, v := range map[string]string{
		KeyGeneratedAt: k.GeneratedAt.Format(time.RFC3339),
		KeyGeneratedBy: k.GeneratedBy,
		KeyFingerprint: Fingerprint(k),
	} {
		if err := repo.Set(ctx, key, db.EncryptedString(v)); err != nil {
			return fmt.Errorf("recoverykit: record export: %w", err)
		}
	}
	return nil
}

// LoadStatus reports the last export and whether it is out of date, by
// comparing its fingerprint with the one of a kit built now.
func LoadStatus(ctx context.Context, src Source) (Status, error) {
	rows, err := src.Settings.GetMany(ctx, keyPrefix)
	if err != nil {
		return Status{}, fmt.Errorf("recoverykit: load status: %w", err)
	}
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		m[r.Key] = string(r.Value)
	}
	var st Status
	if v := m[KeyGeneratedAt]; v != "" {
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			st.Generated = true
			st.GeneratedAt = &t
		}
	}
	if !st.Generated {
		return st, nil
	}
	st.GeneratedBy = m[KeyGeneratedBy]
	k, err := Build(ctx, src, "", time.Now())
	if err != nil {
		return Status{}, err
	}
	st.Stale = Fingerprint(k) != m[KeyFingerprint]
	return st, nil
}
