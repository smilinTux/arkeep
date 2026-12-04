package envfile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []Entry
	}{
		{"empty", "", nil},
		{"comments and blanks", "# a\n\n; b\n   \n", nil},
		{"plain", "A=1\nB=two\n", []Entry{{"A", "1"}, {"B", "two"}}},
		{"spaces around", "  A =  x y  \n", []Entry{{"A", "x y"}}},
		{"empty value", "A=\n", []Entry{{"A", ""}}},
		{"value keeps equals sign", "A=b=c\n", []Entry{{"A", "b=c"}}},
		{"hash inside value is kept", "A=pa#ss\n", []Entry{{"A", "pa#ss"}}},
		{"double quotes", `A="x y"` + "\n", []Entry{{"A", "x y"}}},
		{"single quotes", "A='x y'\n", []Entry{{"A", "x y"}}},
		{"quotes keep inner spaces", `A=" x "` + "\n", []Entry{{"A", " x "}}},
		{"mismatched quotes are literal", `A="x'` + "\n", []Entry{{"A", `"x'`}}},
		{"lone quote is literal", `A="` + "\n", []Entry{{"A", `"`}}},
		{"windows path is not an escape", `A=C:\Program Files\Arkeep\ca.crt` + "\n", []Entry{{"A", `C:\Program Files\Arkeep\ca.crt`}}},
		{"crlf", "A=1\r\nB=2\r\n", []Entry{{"A", "1"}, {"B", "2"}}},
		{"byte order mark", "\ufeffA=1\r\n", []Entry{{"A", "1"}}},
		{"byte order mark before a comment", "\ufeff# c\nA=1\n", []Entry{{"A", "1"}}},
		{"no final newline", "A=1", []Entry{{"A", "1"}}},
		{"later duplicate stays in order", "A=1\nA=2\n", []Entry{{"A", "1"}, {"A", "2"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(tt.in))
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Parse() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseRejectsBadLinesWithoutEchoingValues(t *testing.T) {
	const secret = "s3cr3t-value"
	for _, in := range []string{
		"A=1\nnot a setting " + secret + "\n",
		"=" + secret + "\n",
		"1A=" + secret + "\n",
		"A B=" + secret + "\n",
		"A-B=" + secret + "\n",
	} {
		_, err := Parse(strings.NewReader(in))
		if err == nil {
			t.Fatalf("Parse(%q) succeeded, want an error", in)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q contains the value", err)
		}
	}
	_, err := Parse(strings.NewReader("A=1\nbad\n"))
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("error = %v, want it to name line 2", err)
	}
}

func TestApplyKeepsEnvironmentOverFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.env")
	content := "ENVFILE_TEST_FROM_FILE=file\nENVFILE_TEST_BOTH=file\nENVFILE_TEST_EMPTY_ENV=file\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ENVFILE_TEST_BOTH", "env")
	t.Setenv("ENVFILE_TEST_EMPTY_ENV", "")
	// t.Setenv registers the cleanup of a variable that was unset before.
	t.Setenv("ENVFILE_TEST_FROM_FILE", "")
	if err := os.Unsetenv("ENVFILE_TEST_FROM_FILE"); err != nil {
		t.Fatal(err)
	}

	set, err := Apply(path, true)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if want := []string{"ENVFILE_TEST_FROM_FILE"}; !reflect.DeepEqual(set, want) {
		t.Errorf("Apply() set %v, want %v", set, want)
	}
	for name, want := range map[string]string{
		"ENVFILE_TEST_FROM_FILE": "file",
		"ENVFILE_TEST_BOTH":      "env",
		"ENVFILE_TEST_EMPTY_ENV": "", // present but empty still counts as set
	} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestApplyMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "absent.env")
	if set, err := Apply(path, false); err != nil || set != nil {
		t.Errorf("Apply(absent, false) = %v, %v; want nil, nil", set, err)
	}
	if _, err := Apply(path, true); err == nil {
		t.Error("Apply(absent, true) succeeded, want an error")
	}
}

func TestApplyBadFileNamesThePathNotTheValue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.env")
	if err := os.WriteFile(path, []byte("A=1\nsecret-without-equals\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Apply(path, false)
	if err == nil {
		t.Fatal("Apply() succeeded, want an error")
	}
	if !strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "secret-without-equals") {
		t.Errorf("error = %q, want the path and no value", err)
	}
}

func TestRenderRoundTrip(t *testing.T) {
	entries := []Entry{
		{"ARKEEP_SERVER_ADDR", "backup.example.com:9090"},
		{"ARKEEP_AGENT_SECRET", "pa#ss=word"},
		{"ARKEEP_GRPC_TLS_CA", `C:\Program Files\Arkeep\ca.crt`},
		{"ARKEEP_AGENT_HOSTNAME", " padded "},
		{"QUOTED", `"inner"`},
		{"APOS", "'x"},
		{"EMPTY", ""},
	}
	data, err := Render("Arkeep agent\n\nsecond paragraph", entries)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if !strings.HasPrefix(string(data), "# Arkeep agent\n#\n# second paragraph\n\n") {
		t.Errorf("header = %q", data)
	}
	got, err := Parse(strings.NewReader(string(data)))
	if err != nil {
		t.Fatalf("Parse(Render()) error = %v", err)
	}
	if !reflect.DeepEqual(got, entries) {
		t.Errorf("round trip = %#v, want %#v", got, entries)
	}
}

func TestRenderRejects(t *testing.T) {
	for _, e := range []Entry{
		{"A", "line\nbreak"},
		{"A", "carriage\rreturn"},
		{"bad name", "x"},
		{"", "x"},
		{"A", `"both' ` + `"'`},
	} {
		if _, err := Render("", []Entry{e}); err == nil {
			t.Errorf("Render(%q) succeeded, want an error", e)
		}
	}
}
