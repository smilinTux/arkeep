package restic

import (
	"os"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/shared/s3provider"
)

// TestS3ProbeRemoteEnv_ProviderOptions checks that the probe reaches an S3
// destination with its provider options, as restic does: the bucket lookup
// style, ListObjects V1 and the custom CA.
func TestS3ProbeRemoteEnv_ProviderOptions(t *testing.T) {
	const bundle = "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----"
	w := &Wrapper{resticBin: "/fake/restic", rcloneBin: "/fake/rclone", logger: zap.NewNop()}
	remote := func(loc s3Location, env map[string]string) map[string]string {
		m := map[string]string{}
		for _, kv := range w.s3ProbeRemoteEnv(Destination{Type: DestS3, RepoURL: "s3:" + loc.endpoint + "/" + loc.bucket, Env: env}, loc) {
			k, v, _ := strings.Cut(kv, "=")
			m[strings.TrimPrefix(k, "RCLONE_CONFIG_ARKEEPPROBE_")] = v
		}
		return m
	}
	minio := s3Location{endpoint: "https://minio.lan:9000", host: "minio.lan:9000", bucket: "b"}
	aws := s3Location{endpoint: "s3.amazonaws.com", host: "s3.amazonaws.com", bucket: "b"}

	plain := remote(minio, nil)
	if plain["FORCE_PATH_STYLE"] != "true" || plain["LIST_VERSION"] != "" || plain["RCLONE_CA_CERT"] != "" {
		t.Errorf("without options = %v, want path style, default listing, no CA", plain)
	}
	if got := remote(minio, map[string]string{s3provider.EnvBucketLookup: s3provider.BucketLookupDNS}); got["FORCE_PATH_STYLE"] != "false" {
		t.Errorf("bucket lookup dns: FORCE_PATH_STYLE = %q, want false", got["FORCE_PATH_STYLE"])
	}
	if got := remote(aws, map[string]string{s3provider.EnvBucketLookup: s3provider.BucketLookupPath}); got["FORCE_PATH_STYLE"] != "true" {
		t.Errorf("bucket lookup path: FORCE_PATH_STYLE = %q, want true", got["FORCE_PATH_STYLE"])
	}
	if got := remote(minio, map[string]string{s3provider.EnvListObjectsV1: "true"}); got["LIST_VERSION"] != "1" {
		t.Errorf("ListObjects V1: LIST_VERSION = %q, want 1", got["LIST_VERSION"])
	}

	path := remote(minio, map[string]string{s3provider.EnvCACert: bundle})["RCLONE_CA_CERT"]
	if path == "" {
		t.Fatal("custom CA: RCLONE_CA_CERT not set")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != bundle {
		t.Errorf("CA file content = %q, want %q", content, bundle)
	}
}
