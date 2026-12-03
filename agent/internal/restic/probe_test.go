package restic

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/arkeep-io/arkeep/shared/probe"
)

func TestCheckFromErr(t *testing.T) {
	tests := []struct {
		msg  string
		want string
	}{
		{"operation error S3: PutObject, https response error StatusCode: 403, api error AccessDenied: Access Denied", probe.Denied},
		{"Failed to rcat: AccessDenied: not entitled", probe.Denied},
		{"InvalidAccessKeyId: The key is not valid", probe.Denied},
		{"open /mnt/backups/.arkeep-probe/x: permission denied", probe.Denied},
		{"mkdir /mnt/ro: read-only file system", probe.Denied},
		{"dial tcp 192.0.2.1:443: connect: connection refused", probe.Failed},
		{"NoSuchBucket: The specified bucket does not exist", probe.Failed},
	}
	for _, tt := range tests {
		if got := checkFromErr(errors.New(tt.msg)); got.Status != tt.want || got.Detail != tt.msg {
			t.Errorf("checkFromErr(%q) = %+v, want status %s", tt.msg, got, tt.want)
		}
	}
	if got := checkFromErr(nil); got.Status != probe.Allowed {
		t.Errorf("checkFromErr(nil) = %+v", got)
	}
}

func TestRcloneMessage(t *testing.T) {
	stderr := "2026/12/03 01:37:56 ERROR : error listing: operation error S3: ListObjects, https response error StatusCode: 403, RequestID: 364254C67E3E53BC, HostID: MzY0Mg==, api error InvalidAccessKeyId: unknown key\n" +
		"2026/12/03 01:37:56 NOTICE: Failed to lsjson with 2 errors: last error was: error in ListJSON: the same again\n"
	want := "error listing: operation error S3: ListObjects, https response error StatusCode: 403, api error InvalidAccessKeyId: unknown key"
	if got := rcloneMessage(stderr); got != want {
		t.Errorf("rcloneMessage = %q, want %q", got, want)
	}
	if got := rcloneMessage("2026/12/03 01:37:56 NOTICE: something odd\n"); got != "NOTICE: something odd" {
		t.Errorf("rcloneMessage without errors = %q", got)
	}
}

func TestParseS3RepoURL(t *testing.T) {
	tests := []struct {
		url  string
		want s3Location
		ok   bool
	}{
		{"s3:s3.amazonaws.com/bucket", s3Location{endpoint: "s3.amazonaws.com", host: "s3.amazonaws.com", bucket: "bucket"}, true},
		{"s3:https://s3.us-west-004.backblazeb2.com/b/team/arkeep/", s3Location{endpoint: "https://s3.us-west-004.backblazeb2.com", host: "s3.us-west-004.backblazeb2.com", bucket: "b", prefix: "team/arkeep"}, true},
		{"s3:http://127.0.0.1:9000/b", s3Location{endpoint: "http://127.0.0.1:9000", host: "127.0.0.1:9000", bucket: "b"}, true},
		{"s3:host-only", s3Location{}, false},
		{"s3:https://host/", s3Location{}, false},
	}
	for _, tt := range tests {
		got, err := parseS3RepoURL(tt.url)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("parseS3RepoURL(%q) = %+v, %v; want %+v, ok=%v", tt.url, got, err, tt.want, tt.ok)
		}
	}
}

func TestS3ProbeEnv(t *testing.T) {
	env := func(loc s3Location, dest map[string]string) map[string]string {
		m := map[string]string{}
		for _, kv := range s3ProbeEnv(dest, loc) {
			k, v, _ := strings.Cut(kv, "=")
			m[strings.TrimPrefix(k, "RCLONE_CONFIG_ARKEEPPROBE_")] = v
		}
		return m
	}
	creds := map[string]string{"aws_access_key_id": "ak", "AWS_SECRET_ACCESS_KEY": "sk"}

	b2 := env(s3Location{endpoint: "https://s3.us-west-004.backblazeb2.com", host: "s3.us-west-004.backblazeb2.com", bucket: "b"}, creds)
	for k, want := range map[string]string{
		"TYPE": "s3", "ENV_AUTH": "false", "ACCESS_KEY_ID": "ak", "SECRET_ACCESS_KEY": "sk",
		"ENDPOINT": "https://s3.us-west-004.backblazeb2.com", "FORCE_PATH_STYLE": "true", "NO_CHECK_BUCKET": "true",
		"REGION": "us-west-004",
	} {
		if b2[k] != want {
			t.Errorf("B2 %s = %q, want %q", k, b2[k], want)
		}
	}

	aws := env(s3Location{endpoint: "s3.amazonaws.com", host: "s3.amazonaws.com", bucket: "b"},
		map[string]string{"AWS_DEFAULT_REGION": "eu-west-3"})
	if aws["FORCE_PATH_STYLE"] != "false" || aws["REGION"] != "eu-west-3" {
		t.Errorf("AWS env = %v, want virtual-hosted requests in eu-west-3", aws)
	}
	if _, ok := env(s3Location{endpoint: "http://minio:9000", host: "minio:9000", bucket: "b"}, nil)["REGION"]; ok {
		t.Error("a region was guessed for an endpoint that carries none")
	}
}

func TestRcloneRoot(t *testing.T) {
	if got := rcloneRoot("gdrive"); got != "gdrive:" {
		t.Errorf("rcloneRoot(gdrive) = %q", got)
	}
	if got := joinRclone(rcloneRoot("arkeepsftp:/srv/restic"), "config"); got != "arkeepsftp:/srv/restic/config" {
		t.Errorf("join = %q", got)
	}
	if got := joinRclone("gdrive:", "config"); got != "gdrive:config" {
		t.Errorf("join = %q", got)
	}
}

// fakeRESTServer answers like rest-server: a repository with a config file,
// basic auth, and deletes refused in append-only mode.
func fakeRESTServer(t *testing.T, appendOnly, hasRepo bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "backup" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodDelete && appendOnly:
			w.WriteHeader(http.StatusForbidden)
		case !hasRepo:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodHead && r.URL.Path == "/repo/config":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/repo/keys/":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestProbeREST(t *testing.T) {
	creds := map[string]string{"RESTIC_REST_USERNAME": "backup", "RESTIC_REST_PASSWORD": "secret"}
	tests := []struct {
		name       string
		appendOnly bool
		hasRepo    bool
		env        map[string]string
		want       [4]string // list, read, write, delete
	}{
		{"append-only server", true, true, creds, [4]string{probe.Allowed, probe.Allowed, probe.Skipped, probe.Denied}},
		{"server that allows deletes", false, true, creds, [4]string{probe.Allowed, probe.Allowed, probe.Skipped, probe.Allowed}},
		{"no repository yet", false, false, creds, [4]string{probe.Skipped, probe.Skipped, probe.Skipped, probe.Allowed}},
		{"wrong password", false, true, map[string]string{"RESTIC_REST_USERNAME": "backup", "RESTIC_REST_PASSWORD": "nope"}, [4]string{probe.Denied, probe.Denied, probe.Skipped, probe.Denied}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := fakeRESTServer(t, tt.appendOnly, tt.hasRepo)
			r := probeREST(context.Background(), Destination{Type: DestRest, RepoURL: "rest:" + srv.URL + "/repo", Env: tt.env})
			got := [4]string{r.List.Status, r.Read.Status, r.Write.Status, r.Delete.Status}
			if r.Reachable.Status != probe.Allowed || got != tt.want {
				t.Errorf("reachable %s, list/read/write/delete = %v, want %v (%+v)", r.Reachable.Status, got, tt.want, r)
			}
		})
	}

	r := probeREST(context.Background(), Destination{Type: DestRest, RepoURL: "rest:http://127.0.0.1:1/repo"})
	if r.Reachable.Status != probe.Failed || r.Delete.Status != probe.Skipped {
		t.Errorf("unreachable server: %+v", r)
	}
}

func TestProbeEnvLeavesOutRepositoryVariables(t *testing.T) {
	w := &Wrapper{resticBin: "/fake/restic", rcloneBin: "/fake/rclone"}
	env := w.probeEnv(Destination{RepoURL: "s3:h/b", Password: "repo-pass", Env: map[string]string{
		"AWS_ACCESS_KEY_ID": "ak", "LD_PRELOAD": "/tmp/x.so",
	}}, []string{"EXTRA=1"})
	if slices.ContainsFunc(env, func(kv string) bool {
		return strings.HasPrefix(kv, "RESTIC_") || strings.HasPrefix(kv, "LD_PRELOAD=")
	}) {
		t.Errorf("probe env carries repository or disallowed variables: %v", env)
	}
	if !slices.Contains(env, "AWS_ACCESS_KEY_ID=ak") || !slices.Contains(env, "EXTRA=1") {
		t.Errorf("probe env lacks the backend variables: %v", env)
	}
}
