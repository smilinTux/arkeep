package restic

import (
	"slices"
	"testing"

	"github.com/arkeep-io/arkeep/shared/retention"
)

// TestBuildForgetArgs_Options covers the keep-within, keep-tag and prune
// options. The zero options must leave the arguments exactly as they were
// before the options existed (TestBuildForgetArgs).
func TestBuildForgetArgs_Options(t *testing.T) {
	const tag = "policy:abc"
	head := []string{"forget", "--prune", "--json", "--cleanup-cache", "--group-by", "paths,tags", "--tag", tag}
	headNoPrune := []string{"forget", "--json", "--cleanup-cache", "--group-by", "paths,tags", "--tag", tag}
	tests := []struct {
		name    string
		policy  RetentionPolicy
		want    []string
		wantErr bool
	}{
		{
			name:   "zero options change nothing",
			policy: RetentionPolicy{Daily: 7, Options: retention.Options{}, Prune: retention.Prune{}},
			want:   append(slices.Clone(head), "--keep-daily", "7"),
		},
		{
			name: "every keep-within rule after the counts, in order",
			policy: RetentionPolicy{Last: 1, Options: retention.Options{
				Within: "2d", WithinHourly: "48h", WithinDaily: "30d", WithinWeekly: "3m", WithinMonthly: "1y", WithinYearly: "10y",
			}},
			want: append(slices.Clone(head),
				"--keep-last", "1",
				"--keep-within", "2d", "--keep-within-hourly", "48h", "--keep-within-daily", "30d",
				"--keep-within-weekly", "3m", "--keep-within-monthly", "1y", "--keep-within-yearly", "10y"),
		},
		{
			name:   "keep-within alone is a keep rule",
			policy: RetentionPolicy{Options: retention.Options{Within: "30d"}},
			want:   append(slices.Clone(head), "--keep-within", "30d"),
		},
		{
			name:   "each keep tag gets its own flag",
			policy: RetentionPolicy{Daily: 7, Options: retention.Options{KeepTags: []string{"keep", "audit:2026"}}},
			want:   append(slices.Clone(head), "--keep-daily", "7", "--keep-tag", "keep", "--keep-tag", "audit:2026"),
		},
		{
			name:   "max unused goes with the inline prune",
			policy: RetentionPolicy{Daily: 7, Prune: retention.Prune{MaxUnused: "10%"}},
			want:   append(slices.Clone(head), "--max-unused", "10%", "--keep-daily", "7"),
		},
		{
			name:   "a separate prune schedule forgets without --prune",
			policy: RetentionPolicy{Daily: 7, Prune: retention.Prune{Separate: true, MaxUnused: "10%"}},
			want:   append(slices.Clone(headNoPrune), "--keep-daily", "7"),
		},
		{
			name:    "invalid duration is refused",
			policy:  RetentionPolicy{Daily: 7, Options: retention.Options{Within: "30 days"}},
			wantErr: true,
		},
		{
			name:    "a keep tag that looks like a flag is refused",
			policy:  RetentionPolicy{Daily: 7, Options: retention.Options{KeepTags: []string{"--keep-last=0"}}},
			wantErr: true,
		},
		{
			name:    "invalid max unused is refused",
			policy:  RetentionPolicy{Daily: 7, Prune: retention.Prune{MaxUnused: "5% --dry-run"}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := buildForgetArgs(tt.policy, []string{tag})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("buildForgetArgs() = %v, want error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("buildForgetArgs() unexpected error: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("buildForgetArgs() =\n%v\nwant\n%v", got, tt.want)
			}
		})
	}
}

func TestRetentionPolicy_IsEnabled_Options(t *testing.T) {
	if !(RetentionPolicy{Options: retention.Options{WithinDaily: "7d"}}).IsEnabled() {
		t.Error("a keep-within rule alone must enable the policy")
	}
	// restic forget with only --keep-tag removes every snapshot without the
	// tag: that is never a policy on its own.
	if (RetentionPolicy{Options: retention.Options{KeepTags: []string{"keep"}}}).IsEnabled() {
		t.Error("a keep tag alone must not enable the policy")
	}
	if (RetentionPolicy{Prune: retention.Prune{Separate: true}}).IsEnabled() {
		t.Error("prune settings alone must not enable the policy")
	}
}

func TestBuildPruneArgs(t *testing.T) {
	for _, tt := range []struct {
		opts retention.Prune
		want []string
	}{
		{retention.Prune{}, []string{"prune"}},
		{retention.Prune{Separate: true}, []string{"prune"}},
		{retention.Prune{Separate: true, MaxUnused: "5%"}, []string{"prune", "--max-unused", "5%"}},
		{retention.Prune{MaxUnused: "unlimited"}, []string{"prune", "--max-unused", "unlimited"}},
		{retention.Prune{MaxUnused: "10G"}, []string{"prune", "--max-unused", "10G"}},
	} {
		got, err := buildPruneArgs(tt.opts)
		if err != nil {
			t.Fatalf("buildPruneArgs(%+v): %v", tt.opts, err)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("buildPruneArgs(%+v) = %v, want %v", tt.opts, got, tt.want)
		}
	}
	if got, err := buildPruneArgs(retention.Prune{MaxUnused: "all of it"}); err == nil {
		t.Errorf("buildPruneArgs accepted an invalid max unused: %v", got)
	}
}
