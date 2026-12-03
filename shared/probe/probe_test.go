package probe

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTrim(t *testing.T) {
	r := Result{
		Write:      Check{Status: Failed, Detail: strings.Repeat("é", MaxDetail)},
		LeftBehind: make([]string, 30),
	}
	r.Trim()
	if len(r.Write.Detail) > MaxDetail || !utf8.ValidString(r.Write.Detail) {
		t.Errorf("detail is %d bytes, valid UTF-8 %v", len(r.Write.Detail), utf8.ValidString(r.Write.Detail))
	}
	if len(r.LeftBehind) != 20 {
		t.Errorf("left behind = %d entries, want 20", len(r.LeftBehind))
	}
}
