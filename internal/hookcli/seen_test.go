package hookcli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	idA = "6b22a51beb00000000006a48"
	idB = "6b22a51eeb00000000006a4a"
)

func seenServer(t *testing.T, status int) (srv *httptest.Server, got *[][]string) {
	t.Helper()
	var mu sync.Mutex
	got = &[][]string{}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			SessionID string   `json:"session_id"`
			IDs       []string `json:"ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		*got = append(*got, append([]string{r.URL.Path, in.SessionID}, in.IDs...))
		mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func writeLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // test temp file
	require.NoError(t, err)
	for _, l := range lines {
		_, err = f.WriteString(l + "\n")
		require.NoError(t, err)
	}
	require.NoError(t, f.Close())
}

func seenPayload(t *testing.T, transcript string) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]string{"hook_event_name": "Stop", "session_id": "s1", "transcript_path": transcript})
	require.NoError(t, err)
	return b
}

// S1 + S2: a marker in a `user` line is reported; the queue entry that is
// written when the message arrives is not.
func TestSendSeen_UserLinesOnly(t *testing.T) {
	srv, got := seenServer(t, http.StatusOK)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr,
		`{"type":"queue-operation","operation":"enqueue","content":"hi\n\n(hero-msg:`+idB+`)"}`,
		`{"type":"user","isMeta":true,"message":{"role":"user","content":"hi\n\n(hero-msg:`+idA+`)"}}`,
	)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	require.Len(t, *got, 1)
	assert.Equal(t, []string{seenURLPath, "s1", idA}, (*got)[0])
}

// A message read during a turn has no `user` line, only an attachment of type
// queued_command. Another attachment that quotes a marker does not count.
func TestSendSeen_ReadDuringATurn(t *testing.T) {
	srv, got := seenServer(t, http.StatusOK)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr,
		`{"type":"queue-operation","operation":"enqueue","content":"hi\n\n(hero-msg:`+idA+`)"}`,
		`{"type":"attachment","attachment":{"type":"queued_command","prompt":"hi\n\n(hero-msg:`+idA+`)","commandMode":"prompt","isMeta":true}}`,
		`{"type":"attachment","attachment":{"type":"file","content":"(hero-msg:`+idB+`)"}}`,
	)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	require.Len(t, *got, 1)
	assert.Equal(t, []string{seenURLPath, "s1", idA}, (*got)[0])
}

// A message that only waits in the queue is not reported.
func TestSendSeen_QueuedOnly(t *testing.T) {
	srv, got := seenServer(t, http.StatusOK)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, `{"type":"queue-operation","operation":"enqueue","content":"(hero-msg:`+idA+`)"}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Empty(t, *got)
}

// S3: a second run without new lines sends nothing; new lines are read
// from where the last scan stopped.
func TestSendSeen_ResumesFromOffset(t *testing.T) {
	srv, got := seenServer(t, http.StatusOK)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	require.Len(t, *got, 1, "nothing new, no request")

	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idB+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	require.Len(t, *got, 2)
	assert.Equal(t, []string{seenURLPath, "s1", idB}, (*got)[1])
}

// A failed post keeps the position, so the ids are sent again next time.
func TestSendSeen_RetriesAfterHubFailure(t *testing.T) {
	srv, got := seenServer(t, http.StatusBadGateway)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Len(t, *got, 2)
}

// A half-written last line waits for the next scan.
func TestScanSeen_OnlyWholeLines(t *testing.T) {
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	require.NoError(t, os.WriteFile(tr, []byte(`{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`), 0o600))
	ids, next, ok := scanSeen(tr, 0)
	require.True(t, ok)
	assert.Empty(t, ids)
	assert.Zero(t, next)
}
