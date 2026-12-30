package retention

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidateDuration(t *testing.T) {
	for _, s := range []string{"30d", "1y", "1y6m", "2y3m4d5h", "48h", "6m", "0y1d", "99999y"} {
		if err := ValidateDuration(s); err != nil {
			t.Errorf("ValidateDuration(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range []string{"", "0d", "0y0m0d0h", "30", "d", "1w", "30D", "1d1y", "-1d", " 30d", "30d ", "1.5d", "100000d", "30d,1y", "--keep-last"} {
		if err := ValidateDuration(s); err == nil {
			t.Errorf("ValidateDuration(%q) = nil, want an error", s)
		}
	}
}

func TestValidateMaxUnused(t *testing.T) {
	for _, s := range []string{"", "0%", "5%", "100%", "unlimited", "0", "1024", "500M", "10G", "2t", "1k"} {
		if err := ValidateMaxUnused(s); err != nil {
			t.Errorf("ValidateMaxUnused(%q) = %v, want nil", s, err)
		}
	}
	for _, s := range []string{"101%", "5 %", "5.5%", "-1", "10GB", "unlimited%", "lots", "%", "10G --dry-run"} {
		if err := ValidateMaxUnused(s); err == nil {
			t.Errorf("ValidateMaxUnused(%q) = nil, want an error", s)
		}
	}
}

func TestOptionsValidate(t *testing.T) {
	valid := Options{Within: "7d", WithinDaily: "30d", WithinWeekly: "3m", WithinMonthly: "1y", WithinYearly: "10y", WithinHourly: "48h", KeepTags: []string{"keep", "policy:abc"}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate(%+v) = %v", valid, err)
	}
	if err := (Options{}).Validate(); err != nil {
		t.Fatalf("zero Options: %v", err)
	}

	tooMany := make([]string, maxKeepTags+1)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("t%d", i)
	}
	for name, o := range map[string]Options{
		"bad within":         {Within: "7 days"},
		"bad within daily":   {WithinDaily: "0d"},
		"bad within yearly":  {WithinYearly: "y"},
		"tag with comma":     {KeepTags: []string{"a,b"}},
		"tag with space":     {KeepTags: []string{"a b"}},
		"tag like a flag":    {KeepTags: []string{"--keep-last"}},
		"empty tag":          {KeepTags: []string{""}},
		"duplicate tag":      {KeepTags: []string{"keep", "keep"}},
		"too many keep tags": {KeepTags: tooMany},
	} {
		if err := o.Validate(); err == nil {
			t.Errorf("%s: Validate(%+v) = nil, want an error", name, o)
		}
	}
	if err := (Options{WithinMonthly: "x"}).Validate(); err == nil || !strings.Contains(err.Error(), "within_monthly") {
		t.Errorf("error does not name the field: %v", err)
	}
}

func TestOptionsIsZeroAndHasWithin(t *testing.T) {
	if !(Options{}).IsZero() || (Options{}).HasWithin() {
		t.Error("zero Options must be zero and have no within rule")
	}
	tagOnly := Options{KeepTags: []string{"keep"}}
	if tagOnly.IsZero() || tagOnly.HasWithin() {
		t.Error("a keep tag alone is not zero, but it is no within rule")
	}
	for _, o := range []Options{{Within: "1d"}, {WithinHourly: "1d"}, {WithinDaily: "1d"}, {WithinWeekly: "1d"}, {WithinMonthly: "1d"}, {WithinYearly: "1d"}} {
		if o.IsZero() || !o.HasWithin() {
			t.Errorf("%+v must have a within rule", o)
		}
	}
}

func TestPrune(t *testing.T) {
	if !(Prune{}).IsZero() {
		t.Error("zero Prune must be zero")
	}
	if (Prune{Separate: true}).IsZero() || (Prune{MaxUnused: "5%"}).IsZero() {
		t.Error("a separate prune or a max unused is not zero")
	}
	if err := (Prune{MaxUnused: "5%"}).Validate(); err != nil {
		t.Error(err)
	}
	if err := (Prune{MaxUnused: "five"}).Validate(); err == nil {
		t.Error("invalid max unused accepted")
	}
}

func TestOptions_Pinned(t *testing.T) {
	id := strings.Repeat("0f", 32)
	o := Options{Pinned: []string{id}}
	if err := o.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	if !o.IsPinned(id) || o.IsPinned(strings.Repeat("0e", 32)) || (Options{}).IsPinned(id) {
		t.Error("IsPinned must hold for the pinned snapshot only")
	}
	if !o.IsZero() || o.HasWithin() {
		t.Error("a pin is not a keep rule")
	}
	for _, bad := range []string{"", "latest", "--prune", "0f0f0f", strings.ToUpper(id)} {
		if err := (Options{Pinned: []string{bad}}).Validate(); err == nil {
			t.Errorf("Validate accepted the pinned ID %q", bad)
		}
	}
}
