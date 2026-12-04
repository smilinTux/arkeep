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
//
// A file only reports what it added once restic has read all of it, and with
// an upload limit restic reads no faster than it uploads: its pack uploader
// holds the reading back once a few packs wait. So the bytes restic has read
// of the files it has not finished (bytes_done less the size of the finished
// ones) count as bytes to upload until the file reports what it really
// added. Without that, a large file or a command's output (one file read for
// the whole backup) added nothing to upload while it was read, and then all
// of it at once, as if none of it had been sent.
type UploadEstimate struct {
	// LimitBytesPerSecond is the upload limit the backup runs with.
	LimitBytesPerSecond uint64 `json:"limit_bytes_per_second"`
	// TotalBytes is what the files read so far added to the repository:
	// the bytes to upload, as far as restic has read, counting the bytes read
	// of files it has not finished as new.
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
	DataSize           uint64 `json:"data_size"`
	DataSizeInRepo     uint64 `json:"data_size_in_repo"`
	MetadataSizeInRepo uint64 `json:"metadata_size_in_repo"`
}

// uploadEstimator follows the events of one restic backup run and estimates
// its upload. It models the upload as a queue drained at the limit: the bytes
// added to the repository enter it as restic reports them, the bytes read of
// unfinished files enter it as restic reads them, and each second of restic's
// own clock (seconds_elapsed) moves up to the limit out of it. When an
// unfinished file turns out to add less than was read (it was partly
// deduplicated or compressed), the queue shrinks to what it really added.
type uploadEstimator struct {
	limit    uint64 // bytes per second
	added    uint64 // what the finished items added to the repository
	finished uint64 // the size of the finished items, as read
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
			ev.UploadEstimate = e.estimate(ev.SecondsElapsed, ev.BytesDone)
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
	e.finished += v.DataSize
}

// estimate advances the queue to restic's clock at elapsed seconds, with
// read bytes read so far (status bytes_done), and returns the estimate.
func (e *uploadEstimator) estimate(elapsed, read uint64) *UploadEstimate {
	if elapsed > e.elapsed {
		e.uploaded += float64(e.limit) * float64(elapsed-e.elapsed)
		e.elapsed = elapsed
	}
	// What the unfinished files have had read so far. The two counts come
	// from different events, so a file can be counted as finished a moment
	// before its last bytes are counted as read.
	total := e.added
	if read > e.finished {
		total += read - e.finished
	}
	// The queue cannot send what has not been read yet.
	if t := float64(total); e.uploaded > t {
		e.uploaded = t
	}
	done := uint64(e.uploaded)
	left := total - done
	return &UploadEstimate{
		LimitBytesPerSecond: e.limit,
		TotalBytes:          total,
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
