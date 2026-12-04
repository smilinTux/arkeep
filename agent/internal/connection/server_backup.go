package connection

import (
	"context"
	"errors"
	"io"

	proto "github.com/arkeep-io/arkeep/shared/proto"
)

// OpenServerBackup opens the FetchServerBackup stream of a self-backup job and
// returns the archive as a reader (implements executor.ServerBackupOpener).
// The stream ends with the context: closing the reader cancels it.
func (m *Manager) OpenServerBackup(ctx context.Context, jobID string) (io.ReadCloser, error) {
	m.mu.RLock()
	client := m.client
	agentID := m.agentID
	m.mu.RUnlock()
	if client == nil {
		return nil, errors.New("not connected to the server")
	}

	ctx, cancel := context.WithCancel(ctx)
	stream, err := client.FetchServerBackup(ctx, &proto.ServerBackupRequest{AgentId: agentID, JobId: jobID})
	if err != nil {
		cancel()
		return nil, err
	}
	return &serverBackupReader{recv: stream.Recv, cancel: cancel}, nil
}

// serverBackupReader reads the data of a stream of ServerBackupChunk messages.
// A clean end of the stream is io.EOF; any other error, such as the server
// failing to dump its database, is returned as is, so restic never stores a
// truncated archive as a good one.
type serverBackupReader struct {
	recv   func() (*proto.ServerBackupChunk, error)
	cancel context.CancelFunc
	buf    []byte
}

func (r *serverBackupReader) Read(p []byte) (int, error) {
	for len(r.buf) == 0 {
		chunk, err := r.recv()
		if err != nil {
			return 0, err
		}
		r.buf = chunk.GetData()
	}
	n := copy(p, r.buf)
	r.buf = r.buf[n:]
	return n, nil
}

func (r *serverBackupReader) Close() error {
	r.cancel()
	return nil
}
