// Package envfile reads and writes the agent's configuration file: a list of
// NAME=VALUE lines, the format of the systemd EnvironmentFile that the Linux
// packages use as /etc/arkeep/agent.env.
//
// The Windows service has no EnvironmentFile and no wrapper script to load
// one, so the agent reads the file itself at start (see Apply). The format is
// deliberately small:
//
//   - blank lines and lines starting with # or ; are ignored;
//   - NAME=VALUE, with optional spaces around the name and the value;
//   - a value wrapped in one pair of matching single or double quotes loses
//     them; nothing else is interpreted, so backslashes in Windows paths stay
//     as they are and a # inside a value is part of the value;
//   - a UTF-8 byte order mark and CRLF line endings are accepted, because
//     Windows PowerShell writes both.
//
// Errors never contain a value: the file holds the agent secret.
package envfile

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

// Entry is one NAME=VALUE setting.
type Entry struct {
	Name  string
	Value string
}

// Parse reads the entries of r in file order.
func Parse(r io.Reader) ([]Entry, error) {
	var entries []Entry
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, "\ufeff")
		}
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || !validName(name) {
			return nil, fmt.Errorf("line %d is not NAME=VALUE", n)
		}
		entries = append(entries, Entry{Name: name, Value: unquote(strings.TrimSpace(value))})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	return entries, nil
}

// ParseFile reads the entries of the file at path.
func ParseFile(path string) ([]Entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only file: close error is non-actionable
	entries, err := Parse(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return entries, nil
}

// Apply sets every entry of the file at path as an environment variable of
// the process, except those the process already has: a variable set in the
// environment wins over the file, as the flags win over both. It returns the
// names it set. A file that does not exist is an error only when mustExist is
// true, so that a default location can be absent.
func Apply(path string, mustExist bool) ([]string, error) {
	entries, err := ParseFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && !mustExist {
			return nil, nil
		}
		return nil, err
	}
	var set []string
	for _, e := range entries {
		if _, present := os.LookupEnv(e.Name); present {
			continue
		}
		if err := os.Setenv(e.Name, e.Value); err != nil {
			return set, fmt.Errorf("%s: set %s: %w", path, e.Name, err)
		}
		set = append(set, e.Name)
	}
	return set, nil
}

// Render formats entries as a file Parse reads back unchanged. header, when
// not empty, is written first as comment lines.
func Render(header string, entries []Entry) ([]byte, error) {
	var b bytes.Buffer
	if header != "" {
		for _, l := range strings.Split(strings.TrimRight(header, "\n"), "\n") {
			if l == "" {
				b.WriteString("#\n")
			} else {
				b.WriteString("# " + l + "\n")
			}
		}
		b.WriteString("\n")
	}
	for _, e := range entries {
		if !validName(e.Name) {
			return nil, fmt.Errorf("invalid setting name %q", e.Name)
		}
		v, err := quote(e.Value)
		if err != nil {
			return nil, fmt.Errorf("setting %s: %w", e.Name, err)
		}
		b.WriteString(e.Name + "=" + v + "\n")
	}
	return b.Bytes(), nil
}

// validName reports whether s is a usable environment variable name.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for i, c := range s {
		switch {
		case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// unquote removes one pair of matching quotes around v.
func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// quote returns v as Parse reads it back: bare when it can be, wrapped in
// quotes when surrounding spaces or quotes would otherwise be lost.
func quote(v string) (string, error) {
	if strings.ContainsAny(v, "\r\n") {
		return "", fmt.Errorf("a value cannot span lines")
	}
	if v == "" || (strings.TrimSpace(v) == v && v[0] != '"' && v[0] != '\'') {
		return v, nil
	}
	switch {
	case !strings.Contains(v, `"`):
		return `"` + v + `"`, nil
	case !strings.Contains(v, `'`):
		return `'` + v + `'`, nil
	}
	return "", fmt.Errorf("a value cannot hold both kinds of quote at its edges")
}
