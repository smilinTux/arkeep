package grpc

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	gws "github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/arkeep-io/arkeep/server/internal/changes"
	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/jobprogress"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
	"github.com/arkeep-io/arkeep/server/internal/websocket"
)

type nopPublisher struct{}

func (nopPublisher) Publish(string, websocket.Message) {}

// TestRecordProgress_ServerBackupForAdminsOnly checks that the progress of a
// server self-backup job reaches the admin changes topic only, and that of
// any other job the common one, through the job type cache of the changes
// decorator and through a plain repository alike.
func TestRecordProgress_ServerBackupForAdminsOnly(t *testing.T) {
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatalf("InitEncryption: %v", err)
	}
	ctx := context.Background()
	gdb := dbtest.New(t)
	agents := repositories.NewAgentRepository(gdb)
	plain := repositories.NewJobRepository(gdb)
	agent := &db.Agent{Name: "a"}
	if err := agents.Create(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	newJob := func(typ string) string {
		j := &db.Job{AgentID: agent.ID, Type: typ, Status: "running"}
		if err := plain.Create(ctx, j); err != nil {
			t.Fatalf("create job: %v", err)
		}
		return j.ID.String()
	}
	sb, backup := newJob(selfbackup.JobType), newJob("backup")

	for name, jobs := range map[string]repositories.JobRepository{
		"changes decorator": changes.NewJobRepository(plain, nopPublisher{}),
		"plain repository":  plain,
	} {
		t.Run(name, func(t *testing.T) {
			s := New(Config{}, nil, agents, jobs, nil, nil, nil, nil, zap.NewNop())
			for id, want := range map[string]string{
				sb:               websocket.AdminChangesTopic,
				backup:           websocket.ChangesTopic,
				uuid.NewString(): websocket.AdminChangesTopic, // no such job
				"not-a-uuid":     websocket.AdminChangesTopic,
			} {
				if got := s.progressTopic(id); got != want {
					t.Errorf("progressTopic(%s) = %q, want %q", id, got, want)
				}
			}
		})
	}

	// End to end: one connection on each topic, the progress of both jobs.
	hubCtx, stop := context.WithCancel(ctx)
	defer stop()
	hub := websocket.NewHub()
	go hub.Run(hubCtx)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.NewClient(hub, w, r, []string{r.URL.Query().Get("topic")}, zap.NewNop())
		if err == nil {
			c.Run()
		}
	}))
	defer srv.Close()
	dial := func(topic string) *gws.Conn {
		conn, _, err := gws.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/?topic="+topic, nil)
		if err != nil {
			t.Fatalf("dial %s: %v", topic, err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	common, admin := dial(websocket.ChangesTopic), dial(websocket.AdminChangesTopic)

	s := New(Config{Progress: jobprogress.New(0)}, nil, agents, changes.NewJobRepository(plain, nopPublisher{}), nil, nil, nil, hub, zap.NewNop())
	const status = `{"message_type":"status","percent_done":0.5}`
	// read returns the job IDs of the job.progress messages conn receives
	// within d.
	read := func(conn *gws.Conn, d time.Duration) []string {
		var ids []string
		_ = conn.SetReadDeadline(time.Now().Add(d))
		for {
			var msg struct {
				Type    string `json:"type"`
				Payload struct {
					JobID string `json:"job_id"`
				} `json:"payload"`
			}
			_, data, err := conn.ReadMessage()
			if err != nil {
				return ids
			}
			if json.Unmarshal(data, &msg) == nil && msg.Type == string(websocket.MsgJobProgress) {
				ids = append(ids, msg.Payload.JobID)
			}
		}
	}
	// The hub registers a connection on its own goroutine: publish until
	// the first message of each job arrives where it should.
	got := map[*gws.Conn][]string{}
	for _, c := range []struct {
		conn *gws.Conn
		job  string
	}{{admin, sb}, {common, backup}} {
		deadline := time.Now().Add(5 * time.Second)
		for len(got[c.conn]) == 0 && time.Now().Before(deadline) {
			s.recordProgress(sb, status)
			s.recordProgress(backup, status)
			got[c.conn] = append(got[c.conn], read(c.conn, 50*time.Millisecond)...)
		}
	}
	s.recordProgress(sb, status)
	s.recordProgress(backup, status)
	got[admin] = append(got[admin], read(admin, 200*time.Millisecond)...)
	got[common] = append(got[common], read(common, 200*time.Millisecond)...)

	for _, id := range got[common] {
		if id == sb {
			t.Fatal("the progress of a server backup job reached the common changes topic")
		}
	}
	for _, id := range got[admin] {
		if id != sb {
			t.Errorf("the admin topic received the progress of job %s", id)
		}
	}
	if len(got[admin]) == 0 || len(got[common]) == 0 {
		t.Fatalf("progress received: admin %d, common %d", len(got[admin]), len(got[common]))
	}
}
