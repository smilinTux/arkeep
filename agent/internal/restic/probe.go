package restic

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/arkeep-io/arkeep/agent/internal/childenv"
	"github.com/arkeep-io/arkeep/shared/probe"
	"github.com/arkeep-io/arkeep/shared/s3provider"
)

// probeTimeout bounds a whole probe. The server waits a little longer
// (agentmanager.destinationProbeTimeout) so it always gets the report.
const probeTimeout = 90 * time.Second

// probeContent is the body of a probe object.
const probeContent = "Arkeep destination probe: safe to delete.\n"

// probeRemote is the synthetic rclone remote the probe of an S3 destination
// uses. It is defined entirely by RCLONE_CONFIG_ARKEEPPROBE_* variables set
// by the probe itself, never by the server.
const probeRemote = "arkeepprobe"

// rcloneProbeFlags make rclone give up quickly: an admin is waiting.
var rcloneProbeFlags = []string{"--retries", "1", "--low-level-retries", "1", "--contimeout", "15s", "--timeout", "30s"}

// Probe tests what dest's credentials can do: reach the backend, list the
// repository, read its config file, write a small object under probe.Dir,
// delete it again (and its stored versions, on a versioned bucket), and
// report versioning, default Object Lock retention and free space where the
// backend shows them. It never touches restic's own files: the only object it
// writes or removes is its own probe object. A failing check is recorded in
// the result, not returned as an error.
func (w *Wrapper) Probe(ctx context.Context, dest Destination) probe.Result {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	var r probe.Result
	switch {
	case strings.HasPrefix(dest.RepoURL, "s3:"):
		r = w.probeS3(ctx, dest)
	case strings.HasPrefix(dest.RepoURL, "rest:"):
		r = probeREST(ctx, dest)
	case strings.HasPrefix(dest.RepoURL, "rclone:"):
		r = probe.Result{Backend: "rclone"}
		w.probeWithRclone(ctx, dest, &r, nil, rcloneRoot(strings.TrimPrefix(dest.RepoURL, "rclone:")))
	default:
		// A local path (already translated by the caller for a container
		// agent); rclone treats a plain path as its local backend.
		r = probe.Result{Backend: "local"}
		w.probeWithRclone(ctx, dest, &r, nil, dest.RepoURL)
	}
	r.Trim()
	return r
}

// rcloneRoot turns the part of an rclone repository URL after "rclone:" into
// an rclone path: a bare remote name gets its colon.
func rcloneRoot(remote string) string {
	if !strings.Contains(remote, ":") {
		return remote + ":"
	}
	return remote
}

// joinRclone appends name to an rclone path.
func joinRclone(root, name string) string {
	if strings.HasSuffix(root, ":") || strings.HasSuffix(root, "/") {
		return root + name
	}
	return root + "/" + name
}

// probeObjectName returns a new, unique probe object path under probe.Dir.
func probeObjectName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return probe.Dir + "/" + time.Now().UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(b)
}

// rcloneEntry is one entry of `rclone lsjson`.
type rcloneEntry struct {
	Name     string            `json:"Name"`
	IsDir    bool              `json:"IsDir"`
	Metadata map[string]string `json:"Metadata"`
}

// probeEnv returns the environment for rclone: the agent's own (without its
// ARKEEP_* variables), the destination's backend variables as restic would
// get them (so an SFTP destination's synthetic remote and known_hosts file
// work), minus the repository variables rclone does not need, plus extra.
func (w *Wrapper) probeEnv(dest Destination, extra []string) []string {
	env := childenv.Filter(os.Environ())
	overlay, _ := w.resticEnv(dest)
	for _, kv := range overlay {
		if !strings.HasPrefix(kv, "RESTIC_") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

// runRclone runs the embedded rclone and returns its standard output. The
// error carries rclone's own message, the last lines of its standard error.
func (w *Wrapper) runRclone(ctx context.Context, env []string, stdin io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, w.rcloneBin, append(append([]string{}, rcloneProbeFlags...), args...)...)
	cmd.Env = env
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := rcloneMessage(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.Bytes(), errors.New(msg)
	}
	return stdout.Bytes(), nil
}

// rcloneLogPrefix is the timestamp rclone puts before each log line.
var rcloneLogPrefix = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)

// s3RequestIDs are the request identifiers in S3 error messages: noise in
// a check's detail.
var s3RequestIDs = regexp.MustCompile(`RequestID: [^,]*, HostID: [^,]*, `)

// rcloneMessage turns rclone's standard error into a check's detail: its
// last ERROR lines without timestamps or request identifiers (the closing
// NOTICE line only repeats the last error), else its last lines.
func rcloneMessage(stderr string) string {
	var errs, all []string
	for _, line := range strings.Split(strings.TrimSpace(stderr), "\n") {
		line = rcloneLogPrefix.ReplaceAllString(strings.TrimSpace(line), "")
		line = s3RequestIDs.ReplaceAllString(line, "")
		if line == "" {
			continue
		}
		all = append(all, line)
		if msg, ok := strings.CutPrefix(line, "ERROR : "); ok {
			errs = append(errs, msg)
		}
	}
	if len(errs) > 0 {
		return lastLines(strings.Join(errs, "\n"), 2)
	}
	return lastLines(strings.Join(all, "\n"), 3)
}

// lastLines returns the last n lines of s.
func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// deniedRe matches the ways backends say "not allowed". Wrong credentials
// count too: the backend answered, but this key may do nothing.
var deniedRe = regexp.MustCompile(`(?i)access ?denied|forbidden|\b40[13]\b|unauthori[sz]ed|permission denied|invalidaccesskeyid|signaturedoesnotmatch|not entitled|operation not permitted|read-only file system`)

// notFoundRe matches "this object or directory does not exist".
var notFoundRe = regexp.MustCompile(`(?i)not found|no such (file|key|bucket)|nosuchkey|nosuchbucket|doesn't exist|does not exist|directory not found|\b404\b`)

// checkFromErr turns the error of an operation into a check.
func checkFromErr(err error) probe.Check {
	if err == nil {
		return probe.Check{Status: probe.Allowed}
	}
	status := probe.Failed
	if deniedRe.MatchString(err.Error()) {
		status = probe.Denied
	}
	return probe.Check{Status: status, Detail: err.Error()}
}

// skipped returns a skipped check.
func skipped(detail string) probe.Check {
	return probe.Check{Status: probe.Skipped, Detail: detail}
}

// probeWithRclone runs the checks through rclone on root, the repository's
// rclone path. extra defines a synthetic remote when the destination is not
// one already (S3).
func (w *Wrapper) probeWithRclone(ctx context.Context, dest Destination, r *probe.Result, extra []string, root string) {
	env := w.probeEnv(dest, extra)
	isS3 := r.Backend == "s3"

	// Reachable and list.
	out, err := w.runRclone(ctx, env, nil, "lsjson", "--max-depth", "1", root)
	hasConfig := false
	repoMissing := false
	switch {
	case err == nil:
		r.Reachable = probe.Check{Status: probe.Allowed}
		r.List = probe.Check{Status: probe.Allowed}
		var entries []rcloneEntry
		if json.Unmarshal(out, &entries) == nil {
			for _, e := range entries {
				hasConfig = hasConfig || (e.Name == "config" && !e.IsDir)
			}
		}
		repoMissing = !hasConfig
	case deniedRe.MatchString(err.Error()):
		r.Reachable = probe.Check{Status: probe.Allowed}
		r.List = checkFromErr(err)
	case notFoundRe.MatchString(err.Error()) && strings.Contains(strings.ToLower(err.Error()), "bucket"):
		// The server answered, but the bucket is not there.
		r.Reachable = probe.Check{Status: probe.Allowed}
		r.List = probe.Check{Status: probe.Failed, Detail: err.Error()}
		repoMissing = true
	case notFoundRe.MatchString(err.Error()):
		// The repository's directory does not exist yet: restic creates it
		// on the first backup.
		r.Reachable = probe.Check{Status: probe.Allowed}
		r.List = skipped("the repository path does not exist yet")
		repoMissing = true
	default:
		r.Reachable = checkFromErr(err)
		if r.Reachable.Status == probe.Denied {
			r.Reachable.Status = probe.Failed
		}
		const why = "the destination could not be reached"
		r.List, r.Read, r.Write, r.Delete = skipped(why), skipped(why), skipped(why), skipped(why)
		return
	}

	// Read the repository's config file.
	if repoMissing {
		r.Read = skipped("there is no repository here yet")
	} else {
		_, err := w.runRclone(ctx, env, nil, "cat", "--head", "64", joinRclone(root, "config"))
		if err != nil && notFoundRe.MatchString(err.Error()) && !deniedRe.MatchString(err.Error()) {
			r.Read = skipped("there is no repository here yet")
		} else {
			r.Read = checkFromErr(err)
		}
	}

	// Write, then delete, a probe object.
	name := probeObjectName()
	object := joinRclone(root, name)
	_, err = w.runRclone(ctx, env, strings.NewReader(probeContent), "rcat", object)
	r.Write = checkFromErr(err)
	if r.Write.Status != probe.Allowed {
		r.Delete = skipped("nothing to delete: the probe object could not be written")
	} else {
		if isS3 {
			w.readRetention(ctx, env, root, name, r)
		}
		_, err = w.runRclone(ctx, env, nil, "deletefile", object)
		r.Delete = checkFromErr(err)
		if err != nil {
			r.LeftBehind = append(r.LeftBehind, name)
		}
	}

	if isS3 {
		w.probeVersions(ctx, env, root, name, r)
	} else {
		// The probe directory is empty again; a bucket has no directories.
		_, _ = w.runRclone(ctx, env, nil, "rmdir", joinRclone(root, probe.Dir))
		w.readQuota(ctx, env, root, r)
	}
}

// readRetention records the Object Lock retention the bucket applied to the
// probe object by default, if any.
func (w *Wrapper) readRetention(ctx context.Context, env []string, root, name string, r *probe.Result) {
	out, err := w.runRclone(ctx, env, nil, "lsjson", "--metadata", "--files-only", joinRclone(root, probe.Dir))
	if err != nil {
		return
	}
	var entries []rcloneEntry
	if json.Unmarshal(out, &entries) != nil {
		return
	}
	base := strings.TrimPrefix(name, probe.Dir+"/")
	for _, e := range entries {
		if e.Name != base {
			continue
		}
		if mode := strings.ToUpper(e.Metadata["object-lock-mode"]); mode != "" {
			r.RetentionMode = mode
			if until, err := time.Parse(time.RFC3339, e.Metadata["object-lock-retain-until-date"]); err == nil {
				until = until.UTC()
				r.RetainUntil = &until
			}
		}
	}
}

// probeVersions reads the bucket's versioning and, when deleting the probe
// object only hid it, tries to remove its stored versions too: that is what
// a key needs to destroy data on a versioned bucket.
func (w *Wrapper) probeVersions(ctx context.Context, env []string, root, name string, r *probe.Result) {
	bucket := root
	if i := strings.Index(root, "/"); i >= 0 {
		bucket = root[:i]
	}
	// A key without s3:GetBucketVersioning gets an error: unknown.
	out, _ := w.runRclone(ctx, env, nil, "backend", "versioning", bucket)
	switch strings.ToLower(strings.TrimSpace(string(out))) {
	case "enabled":
		r.Versioning = probe.VersioningEnabled
	case "suspended":
		r.Versioning = probe.VersioningSuspended
	case "unversioned":
		r.Versioning = probe.VersioningUnversioned
	default:
		r.Versioning = probe.VersioningUnknown
	}

	if r.Delete.Status != probe.Allowed {
		const why = "the probe object could not be deleted"
		r.VersionDelete = &probe.Check{Status: probe.Skipped, Detail: why}
		return
	}
	dir := joinRclone(root, probe.Dir)
	out, err := w.runRclone(ctx, env, nil, "lsjson", "--files-only", "--s3-versions", dir)
	if err != nil {
		c := checkFromErr(err)
		c.Detail = "cannot list the stored versions: " + c.Detail
		r.VersionDelete = &c
		return
	}
	var entries []rcloneEntry
	_ = json.Unmarshal(out, &entries)
	// rclone names an old version "<name>-v<timestamp>".
	prefix := strings.TrimPrefix(name, probe.Dir+"/") + "-v"
	var versions []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name, prefix) {
			versions = append(versions, e.Name)
		}
	}
	if len(versions) == 0 {
		r.VersionDelete = &probe.Check{Status: probe.Skipped, Detail: "deleting removed the object: the bucket keeps no versions"}
		return
	}
	result := probe.Check{Status: probe.Allowed}
	for _, v := range versions {
		_, err := w.runRclone(ctx, env, nil, "deletefile", "--s3-versions", joinRclone(dir, v))
		if err != nil {
			result = checkFromErr(err)
			r.LeftBehind = append(r.LeftBehind, probe.Dir+"/"+v)
		}
	}
	r.VersionDelete = &result
}

// readQuota records the space the backend reports, when it reports any.
func (w *Wrapper) readQuota(ctx context.Context, env []string, root string, r *probe.Result) {
	out, err := w.runRclone(ctx, env, nil, "about", "--json", root)
	if err != nil {
		return
	}
	var about struct {
		Total *int64 `json:"total"`
		Free  *int64 `json:"free"`
	}
	if json.Unmarshal(out, &about) == nil {
		r.TotalBytes, r.FreeBytes = about.Total, about.Free
	}
}

// s3Location is where an S3 repository lives.
type s3Location struct {
	endpoint string // with its scheme when the URL has one
	host     string
	bucket   string
	prefix   string
}

// parseS3RepoURL splits a restic S3 repository URL
// ("s3:[http[s]://]host/bucket[/prefix]").
func parseS3RepoURL(repoURL string) (s3Location, error) {
	rest := strings.TrimPrefix(repoURL, "s3:")
	scheme := ""
	for _, s := range []string{"https://", "http://"} {
		if strings.HasPrefix(rest, s) {
			scheme, rest = s, rest[len(s):]
			break
		}
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return s3Location{}, errors.New("cannot read the endpoint and bucket from the repository URL")
	}
	loc := s3Location{endpoint: scheme + parts[0], host: parts[0], bucket: parts[1]}
	if len(parts) == 3 {
		loc.prefix = strings.Trim(parts[2], "/")
	}
	return loc, nil
}

// endpointRegionRe reads the region out of endpoints shaped like
// s3.<region>.example.com or s3-<region>.example.com.
var endpointRegionRe = regexp.MustCompile(`^s3[.-]([a-z0-9-]+)\.`)

// s3ProbeEnv defines the synthetic rclone remote for an S3 destination from
// the destination's own variables, the way restic's S3 backend reads them:
// the destination's bucket lookup (s3provider.EnvBucketLookup), else
// path-style requests except for AWS and Google, as restic's default bucket
// lookup does; ListObjects V1 when the destination asks for it; and no bucket
// creation or check, which a scoped key may not be allowed. The custom CA
// is added by probeS3, which writes it to a file.
func s3ProbeEnv(env map[string]string, loc s3Location) []string {
	value := func(name string) string { return envLookup(env, name) }
	host := strings.ToLower(loc.host)
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	pathStyle := !strings.HasSuffix(host, "amazonaws.com") && !strings.HasSuffix(host, "googleapis.com")
	switch value(s3provider.EnvBucketLookup) {
	case s3provider.BucketLookupPath:
		pathStyle = true
	case s3provider.BucketLookupDNS:
		pathStyle = false
	}
	region := value("AWS_DEFAULT_REGION")
	if region == "" {
		if m := endpointRegionRe.FindStringSubmatch(host); m != nil {
			region = m[1]
		}
	}
	p := "RCLONE_CONFIG_" + strings.ToUpper(probeRemote) + "_"
	out := []string{
		p + "TYPE=s3",
		p + "PROVIDER=Other",
		p + "ENV_AUTH=false",
		p + "ACCESS_KEY_ID=" + value("AWS_ACCESS_KEY_ID"),
		p + "SECRET_ACCESS_KEY=" + value("AWS_SECRET_ACCESS_KEY"),
		p + "ENDPOINT=" + loc.endpoint,
		p + "FORCE_PATH_STYLE=" + fmt.Sprint(pathStyle),
		p + "NO_CHECK_BUCKET=true",
	}
	if region != "" {
		out = append(out, p+"REGION="+region)
	}
	if value(s3provider.EnvListObjectsV1) == "true" {
		out = append(out, p+"LIST_VERSION=1")
	}
	return out
}

// probeS3 probes an S3 destination through a synthetic rclone remote.
func (w *Wrapper) probeS3(ctx context.Context, dest Destination) probe.Result {
	r := probe.Result{Backend: "s3"}
	loc, err := parseS3RepoURL(dest.RepoURL)
	if err != nil {
		r.Reachable = probe.Check{Status: probe.Failed, Detail: err.Error()}
		const why = "the destination could not be reached"
		r.List, r.Read, r.Write, r.Delete = skipped(why), skipped(why), skipped(why), skipped(why)
		return r
	}
	root := probeRemote + ":" + loc.bucket
	if loc.prefix != "" {
		root += "/" + loc.prefix
	}
	w.probeWithRclone(ctx, dest, &r, w.s3ProbeRemoteEnv(dest, loc), root)
	return r
}

// s3ProbeRemoteEnv returns the rclone variables of an S3 probe: the synthetic
// remote (s3ProbeEnv) and the custom CA of a self-hosted endpoint, written to
// a private file as it is for restic (RESTIC_CACERT, which probeEnv leaves
// out).
func (w *Wrapper) s3ProbeRemoteEnv(dest Destination, loc s3Location) []string {
	allowed, _ := filterDestEnv(dest.Env)
	extra := s3ProbeEnv(allowed, loc)
	if ca := envLookup(allowed, s3provider.EnvCACert); strings.TrimSpace(ca) != "" {
		extra = append(extra, "RCLONE_CA_CERT="+w.caCertFile(ca))
	}
	return extra
}

// restHTTPClient is the client of REST probes. A variable so tests can
// replace it.
var restHTTPClient = &http.Client{Timeout: 30 * time.Second}

// probeREST probes a rest-server repository over its HTTP API. It writes
// nothing: a REST server only stores restic's own files, and a stray one
// would be read by restic. Delete is tried on a snapshot file that does not
// exist: an append-only server refuses any delete outside locks/ (403),
// while a server that allows deletes answers that the file is missing (404).
func probeREST(ctx context.Context, dest Destination) probe.Result {
	r := probe.Result{Backend: "rest"}
	r.Write = skipped("not tried on a REST server, which only stores restic's own files")
	unreachable := func(c probe.Check) probe.Result {
		r.Reachable = c
		const why = "the destination could not be reached"
		r.List, r.Read, r.Delete = skipped(why), skipped(why), skipped(why)
		return r
	}

	base, err := url.Parse(strings.TrimPrefix(dest.RepoURL, "rest:"))
	if err != nil || base.Host == "" {
		return unreachable(probe.Check{Status: probe.Failed, Detail: "cannot read the REST server URL"})
	}
	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
	}
	allowed, _ := filterDestEnv(dest.Env)
	user, pass := envLookup(allowed, "RESTIC_REST_USERNAME"), envLookup(allowed, "RESTIC_REST_PASSWORD")
	if base.User != nil {
		if user == "" {
			user = base.User.Username()
		}
		if p, ok := base.User.Password(); ok && pass == "" {
			pass = p
		}
		base.User = nil
	}

	do := func(method, rel string) (int, error) {
		u := *base
		u.Path += rel
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return 0, err
		}
		req.Header.Set("Accept", "application/vnd.x.restic.rest.v2")
		if user != "" || pass != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := restHTTPClient.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return resp.StatusCode, nil
	}
	statusCheck := func(code int, missing string) probe.Check {
		switch {
		case code >= 200 && code < 300:
			return probe.Check{Status: probe.Allowed}
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			return probe.Check{Status: probe.Denied, Detail: fmt.Sprintf("HTTP %d %s", code, http.StatusText(code))}
		case code == http.StatusNotFound && missing != "":
			return skipped(missing)
		default:
			return probe.Check{Status: probe.Failed, Detail: fmt.Sprintf("HTTP %d %s", code, http.StatusText(code))}
		}
	}

	code, err := do(http.MethodHead, "config")
	if err != nil {
		return unreachable(probe.Check{Status: probe.Failed, Detail: err.Error()})
	}
	r.Reachable = probe.Check{Status: probe.Allowed}
	r.Read = statusCheck(code, "there is no repository here yet")

	if code, err = do(http.MethodGet, "keys/"); err != nil {
		r.List = probe.Check{Status: probe.Failed, Detail: err.Error()}
	} else {
		r.List = statusCheck(code, "there is no repository here yet")
	}

	b := make([]byte, 32)
	_, _ = rand.Read(b)
	if code, err = do(http.MethodDelete, "snapshots/"+hex.EncodeToString(b)); err != nil {
		r.Delete = probe.Check{Status: probe.Failed, Detail: err.Error()}
	} else if code == http.StatusNotFound {
		r.Delete = probe.Check{Status: probe.Allowed, Detail: "the server accepts deletes: it is not append-only"}
	} else if code == http.StatusForbidden {
		r.Delete = probe.Check{Status: probe.Denied, Detail: "HTTP 403: the server refuses deletes, as an append-only rest-server does"}
	} else {
		r.Delete = statusCheck(code, "")
	}
	return r
}

// envLookup returns the value of the variable name in env, compared
// case-insensitively like filterDestEnv.
func envLookup(env map[string]string, name string) string {
	for k, v := range env {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}
