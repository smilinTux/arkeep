// Package jobprogress keeps the last progress the agents reported for their
// running jobs, so that the pages listing jobs (job list, dashboard, policy
// and agent pages) can show how far each one is without following every
// job's own log stream.
//
// Progress arrives in the job log as restic telemetry (see
// grpc.Server.StreamLogs), which is relayed live on job:<id> and never stored.
// The Tracker remembers the latest event of each running job in memory: it is
// gone after a restart, and the next event of the job brings it back.
package jobprogress

import (
	"encoding/json"
	"sync"
	"time"
)

// PublishInterval is how often at most the progress of one job is announced
// to every client: list rows only need a glance, and restic reports several
// times a second.
const PublishInterval = time.Second

// Progress is the progress of a running job, from the last restic event its
// agent reported.
type Progress struct {
	// DestinationID is the destination a backup is writing to, and Source
	// the command source it is running ("" for the regular sources). Both
	// are empty for agents that do not report them, and for checks.
	DestinationID string `json:"destination_id,omitempty"`
	Source        string `json:"source,omitempty"`
	// PercentDone is the share done, from 0 to 1: of the bytes for a backup,
	// of the items of the current phase for a check.
	PercentDone float64 `json:"percent_done"`
	BytesDone   uint64  `json:"bytes_done"`
	TotalBytes  uint64  `json:"total_bytes"`
	FilesDone   uint64  `json:"files_done"`
	TotalFiles  uint64  `json:"total_files"`
	// SecondsElapsed is how long restic has been running for the current
	// destination; SecondsRemaining is its estimate of the rest, 0 while it
	// has none.
	SecondsElapsed   uint64 `json:"seconds_elapsed"`
	SecondsRemaining uint64 `json:"seconds_remaining,omitempty"`
	// Phase is the phase of an integrity check ("index", "packs",
	// "structure", "data"); empty for a backup.
	Phase string `json:"phase,omitempty"`
	// UploadEstimate is the agent's estimate of the upload of a backup that
	// runs with an upload limit, nil otherwise and for older agents.
	UploadEstimate *UploadEstimate `json:"upload_estimate,omitempty"`
	// UpdatedAt is when the server received the event.
	UpdatedAt time.Time `json:"updated_at"`
}

// UploadEstimate is how far the upload of a throttled backup is, as its agent
// estimates it (restic reports the bytes it reads, not the bytes it uploads):
// the bytes to upload so far, the part of them uploaded and the time the rest
// needs at the upload limit. Every figure is an estimate.
type UploadEstimate struct {
	LimitBytesPerSecond uint64 `json:"limit_bytes_per_second"`
	TotalBytes          uint64 `json:"total_bytes"`
	BytesDone           uint64 `json:"bytes_done"`
	SecondsRemaining    uint64 `json:"seconds_remaining"`
}

// Event is the payload of a websocket "job.progress" message.
type Event struct {
	JobID string `json:"job_id"`
	Progress
}

// resticEvent holds the fields of the restic telemetry a Progress is made
// of: a backup's status event (with the destination the agent adds) and a
// check's check_status event.
type resticEvent struct {
	MessageType      string  `json:"message_type"`
	DestinationID    string  `json:"destination_id"`
	Source           string  `json:"source"`
	PercentDone      float64 `json:"percent_done"`
	BytesDone        uint64  `json:"bytes_done"`
	TotalBytes       uint64  `json:"total_bytes"`
	FilesDone        uint64  `json:"files_done"`
	TotalFiles       uint64  `json:"total_files"`
	SecondsElapsed   uint64  `json:"seconds_elapsed"`
	SecondsRemaining uint64  `json:"seconds_remaining"`
	Phase            string  `json:"phase"`
	Done             uint64  `json:"done"`
	Total            uint64  `json:"total"`

	UploadEstimate *UploadEstimate `json:"upload_estimate"`
}

// Parse reads the progress in a job log message. ok is false for anything
// but a backup's status event or a check's progress (plain log lines, the
// summary and error events of restic).
func Parse(msg string) (p Progress, ok bool) {
	if msg == "" || msg[0] != '{' {
		return Progress{}, false
	}
	var ev resticEvent
	if err := json.Unmarshal([]byte(msg), &ev); err != nil {
		return Progress{}, false
	}
	switch ev.MessageType {
	case "status":
		return Progress{
			DestinationID:    ev.DestinationID,
			Source:           ev.Source,
			PercentDone:      clampFraction(ev.PercentDone),
			BytesDone:        ev.BytesDone,
			TotalBytes:       ev.TotalBytes,
			FilesDone:        ev.FilesDone,
			TotalFiles:       ev.TotalFiles,
			SecondsElapsed:   ev.SecondsElapsed,
			SecondsRemaining: ev.SecondsRemaining,
			UploadEstimate:   ev.UploadEstimate,
		}, true
	case "check_status":
		p := Progress{Phase: ev.Phase}
		if ev.Total > 0 {
			p.PercentDone = clampFraction(float64(ev.Done) / float64(ev.Total))
		}
		return p, true
	}
	return Progress{}, false
}

// clampFraction keeps f within [0, 1]: restic divides the bytes read by the
// bytes its first scan counted, so files that grow during a backup push it
// past 1.
func clampFraction(f float64) float64 {
	switch {
	case f < 0 || f != f: // negative or NaN
		return 0
	case f > 1:
		return 1
	}
	return f
}

// Tracker holds the last progress of each running job. Its methods are safe
// for concurrent use, and do nothing on a nil Tracker, so that callers which
// were not given one (tests) need no checks.
type Tracker struct {
	mu       sync.Mutex
	jobs     map[string]*entry
	interval time.Duration
	now      func() time.Time
}

type entry struct {
	progress  Progress
	published time.Time
}

// New returns a Tracker that asks for a job's progress to be published at
// most once per interval.
func New(interval time.Duration) *Tracker {
	return &Tracker{jobs: make(map[string]*entry), interval: interval, now: time.Now}
}

// Update records p as the progress of job jobID, stamped with the current
// time, and reports whether it is due for publishing: the first progress of
// the job, a change of destination or phase, or interval after the last one
// published.
func (t *Tracker) Update(jobID string, p Progress) (Progress, bool) {
	if t == nil {
		return p, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	p.UpdatedAt = now.UTC()
	e, seen := t.jobs[jobID]
	if !seen {
		e = &entry{}
		t.jobs[jobID] = e
	}
	due := !seen || now.Sub(e.published) >= t.interval ||
		p.DestinationID != e.progress.DestinationID || p.Source != e.progress.Source || p.Phase != e.progress.Phase
	e.progress = p
	if due {
		e.published = now
	}
	return p, due
}

// Get returns the last progress recorded for job jobID.
func (t *Tracker) Get(jobID string) (Progress, bool) {
	if t == nil {
		return Progress{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.jobs[jobID]
	if !ok {
		return Progress{}, false
	}
	return e.progress, true
}

// Remove forgets job jobID, once it ended or its log stream closed.
func (t *Tracker) Remove(jobID string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	delete(t.jobs, jobID)
	t.mu.Unlock()
}
