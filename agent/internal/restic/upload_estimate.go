package restic

import (
	"encoding/json"
	"math"
	"slices"
)

// UploadEstimate is the agent's estimate of a throttled backup's upload,
// attached to restic's status events while an upload limit applies.
//
// restic --json reports the bytes it has read, not the bytes it has
// uploaded. With an upload limit it reads and deduplicates everything in
// seconds, reports percent_done 1, and then uploads for minutes without a
// single figure about it. What restic does report, at verbose level 1, is
// the size each file and directory added to the repository once it has been
// read (verbose_status, data_size_in_repo and metadata_size_in_repo, after
// deduplication and compression). The estimate assumes the upload runs at the
// limit whenever there is data waiting: every figure is an estimate, and the
// real upload can be slower than the limit.
type UploadEstimate struct {
	// LimitBytesPerSecond is the upload limit the backup runs with.
	LimitBytesPerSecond uint64 `json:"limit_bytes_per_second"`
	// TotalBytes is what the files read so far added to the repository:
	// the bytes to upload, as far as restic has read.
	TotalBytes uint64 `json:"total_bytes"`
	// BytesDone is the estimated part of TotalBytes uploaded so far. Once it
	// reaches TotalBytes the estimate has nothing left to say: restic may
	// still be uploading (slower than the limit) or saving the snapshot.
	BytesDone uint64 `json:"bytes_done"`
	// SecondsRemaining is the estimated time the rest of TotalBytes needs
	// at the limit.
	SecondsRemaining uint64 `json:"seconds_remaining"`
}

// verboseStatus is the part of restic's verbose_status event (backup
// --verbose --json) the estimate needs.
type verboseStatus struct {
	Action             string `json:"action"`
	DataSizeInRepo     uint64 `json:"data_size_in_repo"`
	MetadataSizeInRepo uint64 `json:"metadata_size_in_repo"`
}

// uploadEstimator follows the events of one restic backup run and estimates
// its upload. It models the upload as a queue drained at the limit: the bytes
// added to the repository enter it as restic reports them, and each second of
// restic's own clock (seconds_elapsed) moves up to the limit out of it. A
// file's bytes enter only once restic has read the whole file, so while a
// large file is being read the estimate lags behind the real upload: it errs
// towards more time left, never towards a finished upload.
type uploadEstimator struct {
	limit    uint64 // bytes per second
	added    uint64
	uploaded float64
	elapsed  uint64
}

// withUploadEstimate wraps next for a backup that runs with an upload limit
// of limitKiB KiB/s: it consumes restic's verbose_status events (one per file,
// far too many for the job log) and attaches an UploadEstimate to every status
// event. Without a limit it returns next unchanged.
func withUploadEstimate(limitKiB int, next ProgressFunc) ProgressFunc {
	if limitKiB <= 0 {
		return next
	}
	e := &uploadEstimator{limit: uint64(limitKiB) * 1024}
	return func(ev ProgressEvent) error {
		switch ev.MessageType {
		case "verbose_status":
			e.observe(ev.Raw)
			return nil
		case "status":
			ev.UploadEstimate = e.estimate(ev.SecondsElapsed)
		}
		if next != nil {
			return next(ev)
		}
		return nil
	}
}

// observe adds what one file or directory added to the repository.
func (e *uploadEstimator) observe(raw string) {
	var v verboseStatus
	if json.Unmarshal([]byte(raw), &v) != nil || v.Action == "scan_finished" {
		return
	}
	e.added += v.DataSizeInRepo + v.MetadataSizeInRepo
}

// estimate advances the queue to restic's clock at elapsed seconds and
// returns the estimate.
func (e *uploadEstimator) estimate(elapsed uint64) *UploadEstimate {
	if elapsed > e.elapsed {
		e.uploaded += float64(e.limit) * float64(elapsed-e.elapsed)
		e.elapsed = elapsed
	}
	// The queue cannot send what has not been read yet.
	if added := float64(e.added); e.uploaded > added {
		e.uploaded = added
	}
	done := uint64(e.uploaded)
	left := e.added - done
	return &UploadEstimate{
		LimitBytesPerSecond: e.limit,
		TotalBytes:          e.added,
		BytesDone:           done,
		SecondsRemaining:    uint64(math.Ceil(float64(left) / float64(e.limit))),
	}
}

// withVerbose returns restic backup args with --verbose added after --json,
// so that restic reports what each file added (verbose_status). It goes
// before the "--" end-of-options marker, like every other option.
func withVerbose(args []string) []string {
	i := slices.Index(args, "--json")
	if i < 0 {
		return args
	}
	return slices.Insert(slices.Clone(args), i+1, "--verbose")
}
