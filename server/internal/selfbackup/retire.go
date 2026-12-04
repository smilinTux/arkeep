package selfbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/arkeep-io/arkeep/server/internal/agentmanager"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/destutil"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/snapshotsync"
)

// KeyUsage records, per archive key fingerprint, the destinations a
// self-backup encrypted to that key was started for. Retiring a key checks
// those repositories for snapshots still tagged with it. It is guarded by
// keyMu like the keyring.
const KeyUsage = "self_backup.key_usage"

// ErrKeyInUse wraps every reason a key cannot be retired yet.
var ErrKeyInUse = errors.New("the archive key is still needed")

// SnapshotLister lists the tags of every snapshot in a destination's
// repository, through the agent with agentID.
type SnapshotLister interface {
	ListSnapshotTags(ctx context.Context, agentID uuid.UUID, dest *db.Destination, password string) ([][]string, error)
}

// AgentSnapshotLister lists a repository through a connected agent, like the
// snapshot sync does.
type AgentSnapshotLister struct {
	Agents interface {
		RequestSnapshotImport(ctx context.Context, agentID, correlationID string, payloadJSON []byte) (agentmanager.SnapshotImportResult, error)
	}
}

// ListSnapshotTags implements SnapshotLister.
func (l AgentSnapshotLister) ListSnapshotTags(ctx context.Context, agentID uuid.UUID, dest *db.Destination, password string) ([][]string, error) {
	payload, err := json.Marshal(snapshotsync.NewImportPayload(dest, password))
	if err != nil {
		return nil, err
	}
	res, err := l.Agents.RequestSnapshotImport(ctx, agentID.String(), uuid.NewString(), payload)
	if err != nil {
		return nil, err
	}
	if res.Err != "" {
		return nil, errors.New(res.Err)
	}
	out := make([][]string, 0, len(res.Snapshots))
	for _, s := range res.Snapshots {
		out = append(out, s.Tags)
	}
	return out, nil
}

// SetSnapshotLister attaches what RetireKey lists repositories with.
func (s *Service) SetSnapshotLister(l SnapshotLister) { s.lister = l }

func loadKeyUsage(ctx context.Context, repo repositories.SettingsRepository) (map[string][]string, error) {
	usage := map[string][]string{}
	if err := loadJSON(ctx, repo, KeyUsage, &usage); err != nil && !errors.Is(err, repositories.ErrNotFound) {
		return nil, fmt.Errorf("selfbackup: load archive key usage: %w", err)
	}
	return usage, nil
}

// recordKeyUse notes that a self-backup encrypted to the key fp was started
// for destID.
func recordKeyUse(ctx context.Context, repo repositories.SettingsRepository, fp string, destID uuid.UUID) error {
	keyMu.Lock()
	defer keyMu.Unlock()
	usage, err := loadKeyUsage(ctx, repo)
	if err != nil {
		return err
	}
	if slices.Contains(usage[fp], destID.String()) {
		return nil
	}
	usage[fp] = append(usage[fp], destID.String())
	sort.Strings(usage[fp])
	return saveJSON(ctx, repo, KeyUsage, usage)
}

// RetireKey removes an archive key from the keyring, so later recovery kits
// no longer carry it. It is refused for the newest key, while a self-backup is
// queued or running, and while any repository a self-backup with that key was
// written to still holds a snapshot tagged with it (or a self-backup without
// a key tag, which could be one): those snapshots must be forgotten and
// pruned first, with plain restic. A repository that cannot be listed (agent
// offline, no password) refuses too. A destination deleted from Arkeep cannot
// be listed at all: force retires the key anyway, after the administrator
// has checked that repository by hand.
func (s *Service) RetireKey(ctx context.Context, fp string, force bool) (Keyring, error) {
	keys, err := LoadKeyring(ctx, s.settings)
	if err != nil {
		return nil, err
	}
	if _, ok := keys.Find(fp); !ok {
		return nil, ErrKeyNotFound
	}
	if keys[len(keys)-1].Fingerprint() == fp {
		return nil, ErrCurrentKey
	}
	usage, err := loadKeyUsage(ctx, s.settings)
	if err != nil {
		return nil, err
	}
	destIDs := append([]string{}, usage[fp]...)
	// The configured destination is checked too: it holds the self-backups
	// of a key used before usage was recorded.
	if cfg, _, err := LoadSettings(ctx, s.settings); err == nil && cfg.DestinationID != nil && !slices.Contains(destIDs, cfg.DestinationID.String()) {
		destIDs = append(destIDs, cfg.DestinationID.String())
	}
	// A run still in flight may be encrypting to this key and write its
	// snapshot after the listing below: refuse before listing, and again
	// under the lock.
	if err := s.refuseWhileRunning(ctx, destIDs); err != nil {
		return nil, err
	}
	for _, id := range destIDs {
		if err := s.checkRepositoryFree(ctx, id, fp, force); err != nil {
			return nil, err
		}
	}
	// No new self-backup can use this key (it is not the newest and the
	// newest never goes back), so once the repositories are clear and no run
	// is in flight, nothing can add a snapshot of it.
	return removeKey(ctx, s.settings, fp, func(Keyring) error {
		if err := s.refuseWhileRunning(ctx, destIDs); err != nil {
			return err
		}
		delete(usage, fp)
		return saveJSON(ctx, s.settings, KeyUsage, usage)
	})
}

// refuseWhileRunning returns ErrKeyInUse while a self-backup to any of the
// destinations destIDs is queued or running.
func (s *Service) refuseWhileRunning(ctx context.Context, destIDs []string) error {
	for _, id := range destIDs {
		destID, err := uuid.Parse(id)
		if err != nil {
			continue
		}
		active, err := s.jobs.HasActiveJobOfType(ctx, JobType, destID)
		if err != nil {
			return err
		}
		if active {
			return fmt.Errorf("%w: a self-backup is queued or running: retire the key after it ends", ErrKeyInUse)
		}
	}
	return nil
}

// checkRepositoryFree refuses when the repository of destination id may still
// hold a snapshot that needs the key fp.
func (s *Service) checkRepositoryFree(ctx context.Context, id, fp string, force bool) error {
	destID, err := uuid.Parse(id)
	if err != nil {
		return nil
	}
	dest, err := s.dests.GetByID(ctx, destID)
	if errors.Is(err, repositories.ErrNotFound) {
		if force {
			return nil
		}
		return fmt.Errorf("%w: a destination that held self-backups with this key (id %s) was deleted from Arkeep, so its repository cannot be checked: forget its snapshots tagged %s%s with restic, then retire the key with force", ErrKeyInUse, id, KeyTagPrefix, fp)
	}
	if err != nil {
		return err
	}
	if s.lister == nil {
		return fmt.Errorf("%w: repositories cannot be listed on this server", ErrKeyInUse)
	}
	if dest.RetentionAgentID == nil || !s.agentMgr.IsConnected(dest.RetentionAgentID.String()) {
		return fmt.Errorf("%w: the repository of %q cannot be checked: its maintenance agent is not connected", ErrKeyInUse, dest.Name)
	}
	policies, err := s.dests.ListPoliciesByDestination(ctx, dest.ID)
	if err != nil {
		return err
	}
	password := destutil.RepoPassword(dest, policies)
	if password == "" {
		return fmt.Errorf("%w: the repository of %q cannot be checked: its password is unknown", ErrKeyInUse, dest.Name)
	}
	tags, err := s.lister.ListSnapshotTags(ctx, *dest.RetentionAgentID, dest, password)
	if err != nil {
		return fmt.Errorf("%w: the repository of %q could not be listed: %v", ErrKeyInUse, dest.Name, err)
	}
	keyTag := KeyTagPrefix + fp
	tagged, untagged := 0, 0
	for _, t := range tags {
		switch {
		case slices.Contains(t, keyTag):
			tagged++
		case slices.Contains(t, SnapshotTag) && !hasKeyTag(t):
			untagged++
		}
	}
	if tagged > 0 {
		return fmt.Errorf("%w: the repository of %q still holds %d self-backup snapshot(s) encrypted to it: run restic forget --tag %s --prune there first", ErrKeyInUse, dest.Name, tagged, keyTag)
	}
	if untagged > 0 {
		return fmt.Errorf("%w: the repository of %q holds %d self-backup snapshot(s) without a key tag, which may be encrypted to it: forget them (restic snapshots --tag %s shows them) and prune first", ErrKeyInUse, dest.Name, untagged, SnapshotTag)
	}
	return nil
}

func hasKeyTag(tags []string) bool {
	for _, t := range tags {
		if strings.HasPrefix(t, KeyTagPrefix) {
			return true
		}
	}
	return false
}
