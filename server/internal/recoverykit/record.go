package recoverykit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
)

// KeyLastExport records the last export: when, by whom, and the fingerprint
// of what the kit held. One setting, so concurrent exports can never leave a
// date from one and a fingerprint from another. The kit itself is never
// stored.
const KeyLastExport = "recovery_kit.last_export"

// Record is what KeyLastExport holds.
type Record struct {
	GeneratedAt time.Time `json:"generated_at"`
	GeneratedBy string    `json:"generated_by"`
	Fingerprint string    `json:"fingerprint"`
}

// Status is what the settings page shows about the recovery kit.
type Status struct {
	Generated   bool       `json:"generated"`
	GeneratedAt *time.Time `json:"generated_at,omitempty"`
	GeneratedBy string     `json:"generated_by,omitempty"`
	// Stale is true when a destination, a repository password, the archive
	// keys, the self-backup destination or the server key changed after the
	// last export: the kit on paper no longer opens everything.
	Stale bool `json:"stale"`
	// SecondFactorRequired tells the export form to ask for an
	// authentication code: the requesting account has two-factor enabled.
	SecondFactorRequired bool `json:"second_factor_required"`
	// ExportBlockedUntil is set while the requesting account may not export
	// because its two-factor authentication was turned off recently.
	ExportBlockedUntil *time.Time `json:"export_blocked_until,omitempty"`
}

// Export builds, renders and encrypts a kit. It returns the file, its
// suggested name and the record to commit with the audit entry once the
// caller decides to hand the file out (Store.CommitExport). The passphrase is
// checked before anything is read from the database.
func Export(ctx context.Context, src Source, generatedBy, passphrase string, now time.Time) ([]byte, string, Record, error) {
	if err := ValidatePassphrase(passphrase); err != nil {
		return nil, "", Record{}, err
	}
	k, err := Build(ctx, src, generatedBy, now)
	if err != nil {
		return nil, "", Record{}, err
	}
	file, err := Encrypt(Render(k), passphrase, k.GeneratedAt)
	if err != nil {
		return nil, "", Record{}, err
	}
	rec := Record{GeneratedAt: k.GeneratedAt, GeneratedBy: k.GeneratedBy, Fingerprint: Fingerprint(k)}
	return file, "arkeep-recovery-kit-" + k.GeneratedAt.Format("2006-01-02") + ".txt", rec, nil
}

// Store commits an export.
type Store struct{ db *gorm.DB }

// NewStore creates a Store on the server's database.
func NewStore(gdb *gorm.DB) *Store { return &Store{db: gdb} }

// CommitExport writes the audit entry and the export record in one
// transaction: either the export is audited and recorded, or neither, and the
// caller then withholds the file.
func (s *Store) CommitExport(ctx context.Context, entry *db.AuditLog, rec Record) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(entry).Error; err != nil {
			return fmt.Errorf("recoverykit: write audit entry: %w", err)
		}
		if err := tx.Save(&db.Setting{Key: KeyLastExport, Value: db.EncryptedString(b)}).Error; err != nil {
			return fmt.Errorf("recoverykit: record export: %w", err)
		}
		return nil
	})
}

// LoadStatus reports the last export and whether it is out of date, by
// comparing its fingerprint with the one of a kit built now.
func LoadStatus(ctx context.Context, src Source) (Status, error) {
	var st Status
	row, err := src.Settings.Get(ctx, KeyLastExport)
	if errors.Is(err, repositories.ErrNotFound) {
		return st, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf("recoverykit: load status: %w", err)
	}
	var rec Record
	if err := json.Unmarshal([]byte(row.Value), &rec); err != nil {
		return Status{}, fmt.Errorf("recoverykit: unreadable export record: %w", err)
	}
	st.Generated = true
	st.GeneratedAt = &rec.GeneratedAt
	st.GeneratedBy = rec.GeneratedBy
	k, err := Build(ctx, src, "", time.Now())
	if err != nil {
		return Status{}, err
	}
	st.Stale = Fingerprint(k) != rec.Fingerprint
	return st, nil
}
