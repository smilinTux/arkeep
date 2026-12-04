package repositories

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/arkeep-io/arkeep/server/internal/db"
)

// gormSettingsRepository is the GORM-backed implementation of SettingsRepository.
type gormSettingsRepository struct {
	database *gorm.DB
}

// NewSettingsRepository creates a new SettingsRepository backed by GORM.
func NewSettingsRepository(database *gorm.DB) SettingsRepository {
	return &gormSettingsRepository{database: database}
}

// Get retrieves a single setting by its exact key.
func (r *gormSettingsRepository) Get(ctx context.Context, key string) (*db.Setting, error) {
	var s db.Setting
	err := r.database.WithContext(ctx).First(&s, "key = ?", key).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &s, nil
}

// Set upserts a setting. On conflict (key already exists) the value and
// updated_at are overwritten. This avoids a read-before-write on every save.
func (r *gormSettingsRepository) Set(ctx context.Context, key string, value db.EncryptedString) error {
	s := db.Setting{Key: key, Value: value}
	return r.database.WithContext(ctx).
		Save(&s).Error
}

// GetStored returns the value of key as stored, still encrypted, or nil when
// key does not exist. It is the token SwapIfUnchanged compares against.
func (r *gormSettingsRepository) GetStored(ctx context.Context, key string) (*string, error) {
	var stored []string
	if err := r.database.WithContext(ctx).Model(&db.Setting{}).Where("key = ?", key).Limit(1).Pluck("value", &stored).Error; err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, nil
	}
	return &stored[0], nil
}

// SwapIfUnchanged writes value to key only if the stored value is still old,
// as GetStored returned it, or, with old nil, only if key does not exist yet.
// It reports whether it wrote. Of two writers that read the same value, in
// this process or another sharing the database, one wins. A value is
// encrypted with a fresh nonce on every write, so an unchanged stored value
// means no write in between.
func (r *gormSettingsRepository) SwapIfUnchanged(ctx context.Context, key string, old *string, value db.EncryptedString) (bool, error) {
	if old == nil {
		res := r.database.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&db.Setting{Key: key, Value: value})
		return res.RowsAffected == 1, res.Error
	}
	res := r.database.WithContext(ctx).Model(&db.Setting{}).
		Where("key = ? AND value = ?", key, *old).
		Updates(map[string]any{"value": value, "updated_at": time.Now().UTC()})
	return res.RowsAffected == 1, res.Error
}

// GetMany retrieves all settings whose key starts with prefix.
// Useful for loading an entire config namespace (e.g. all "smtp.*" keys).
func (r *gormSettingsRepository) GetMany(ctx context.Context, prefix string) ([]db.Setting, error) {
	var settings []db.Setting
	err := r.database.WithContext(ctx).
		Where("key LIKE ?", prefix+"%").
		Find(&settings).Error
	if err != nil {
		return nil, err
	}
	return settings, nil
}

// Delete removes a setting by key. Silently succeeds if the key is absent
// (idempotent delete is the expected contract for configuration cleanup).
func (r *gormSettingsRepository) Delete(ctx context.Context, key string) error {
	return r.database.WithContext(ctx).
		Delete(&db.Setting{}, "key = ?", key).Error
}
