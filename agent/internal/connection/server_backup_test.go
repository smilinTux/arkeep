package connection

import (
	"errors"
	"io"
	"testing"

	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// chunks returns a recv function yielding the given chunks, then end.
func chunks(end error, data ...string) func() (*proto.ServerBackupChunk, error) {
	i := 0
	return func() (*proto.ServerBackupChunk, error) {
		if i < len(data) {
			i++
			return &proto.ServerBackupChunk{Data: []byte(data[i-1])}, nil
		}
		return nil, end
	}
}

func TestServerBackupReader(t *testing.T) {
	cancelled := false
	r := &serverBackupReader{recv: chunks(io.EOF, "ab", "", "cde"), cancel: func() { cancelled = true }}
	got, err := io.ReadAll(r)
	if err != nil || string(got) != "abcde" {
		t.Fatalf("ReadAll = %q, %v", got, err)
	}
	_ = r.Close()
	if !cancelled {
		t.Error("Close did not cancel the stream")
	}
}

// TestServerBackupReader_Error checks that a stream that fails (the server
// could not dump its database) is an error, not a short but clean archive.
func TestServerBackupReader_Error(t *testing.T) {
	boom := errors.New("rpc error: failed to produce the server backup")
	r := &serverBackupReader{recv: chunks(boom, "partial"), cancel: func() {}}
	got, err := io.ReadAll(r)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the stream error", err)
	}
	if string(got) != "partial" {
		t.Errorf("data = %q", got)
	}
}
