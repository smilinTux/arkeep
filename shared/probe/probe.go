// Package probe defines the result of a destination capability probe: what
// a destination's credentials could do when an agent tried. The agent fills
// it in (agent/internal/restic/probe.go), the server stores it per credential
// role, and the GUI shows it as badges. It travels as JSON inside
// DestinationProbeReport, so a new check needs no protobuf change.
package probe

import (
	"strings"
	"time"
)

// Outcomes of one check.
const (
	// Allowed: the operation succeeded.
	Allowed = "allowed"
	// Denied: the backend refused it for lack of permission (HTTP 401 or
	// 403, AccessDenied, EACCES, an append-only server).
	Denied = "denied"
	// Failed: it failed for another reason (network, missing bucket...).
	Failed = "failed"
	// Skipped: it was not tried, see Detail.
	Skipped = "skipped"
)

// Versioning states of an S3 bucket.
const (
	VersioningEnabled     = "enabled"
	VersioningSuspended   = "suspended"
	VersioningUnversioned = "unversioned"
	// VersioningUnknown: the key may not read the bucket's versioning.
	VersioningUnknown = "unknown"
)

// Dir is the reserved directory, at the root of the repository, that holds
// probe objects. restic only reads its own directories (config, data, index,
// keys, locks, snapshots), so it never sees them.
const Dir = ".arkeep-probe"

// MaxDetail bounds the text of a check's Detail.
const MaxDetail = 500

// Check is the outcome of one check.
type Check struct {
	Status string `json:"status"`
	// Detail says why a check was denied, failed or skipped, in the
	// backend's words (trimmed to MaxDetail).
	Detail string `json:"detail,omitempty"`
}

// Result is what one probe found.
type Result struct {
	// Backend is how the agent reached the destination: "s3", "rest",
	// "local" or "rclone" (SFTP and rclone remotes).
	Backend string `json:"backend"`

	Reachable Check `json:"reachable"`
	List      Check `json:"list"`
	// Read reads the repository's config file; skipped while there is no
	// repository yet.
	Read Check `json:"read"`
	// Write uploads a probe object under Dir.
	Write Check `json:"write"`
	// Delete removes the probe object. On a versioned bucket a delete only
	// hides the object behind a delete marker: VersionDelete then tells
	// whether the key can also remove the stored versions, which is what
	// destroys data; it is nil for backends without versions. On a REST
	// server Delete is tried on a missing snapshot file instead, which an
	// append-only server refuses.
	Delete        Check  `json:"delete"`
	VersionDelete *Check `json:"version_delete,omitempty"`

	// Versioning is the bucket's versioning state (Versioning*), empty for
	// backends without versioning.
	Versioning string `json:"versioning,omitempty"`
	// RetentionMode and RetainUntil are the Object Lock retention the bucket
	// applied to the probe object by default ("GOVERNANCE" or
	// "COMPLIANCE"); empty when none was applied or the backend does not
	// show it.
	RetentionMode string     `json:"retention_mode,omitempty"`
	RetainUntil   *time.Time `json:"retain_until,omitempty"`

	// LeftBehind lists the probe objects (or versions) the probe could not
	// remove, relative to the repository root.
	LeftBehind []string `json:"left_behind,omitempty"`

	// FreeBytes and TotalBytes are the space the backend reports, when it
	// reports any (local disks, SFTP, some rclone backends; not S3).
	FreeBytes  *int64 `json:"free_bytes,omitempty"`
	TotalBytes *int64 `json:"total_bytes,omitempty"`
}

// Trim shortens every Detail to MaxDetail bytes, on a rune boundary, and
// keeps at most 20 LeftBehind entries.
func (r *Result) Trim() {
	for _, c := range []*Check{&r.Reachable, &r.List, &r.Read, &r.Write, &r.Delete, r.VersionDelete} {
		if c != nil && len(c.Detail) > MaxDetail {
			// Cutting may split the last rune: drop what is left of it.
			c.Detail = strings.ToValidUTF8(c.Detail[:MaxDetail], "")
		}
	}
	if len(r.LeftBehind) > 20 {
		r.LeftBehind = r.LeftBehind[:20]
	}
}
