package hookcli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The position stands before a line that no scan can read whole. The next events go on
// behind it, also when the line ends with the scan or takes several scans.
func TestSendSeen_BehindALineLongerThanOneScan(t *testing.T) {
	for name, size := range map[string]int{
		"one byte too long":  seenMaxRead + 1,
		"ends with the scan": seenMaxRead,
		"several scans":      2*seenMaxRead + 10,
	} {
		t.Run(name, func(t *testing.T) {
			srv, got := seenServer(t, http.StatusOK)
			cfg := testCfg(t, srv.URL)
			tr := filepath.Join(t.TempDir(), "t.jsonl")
			payload := seenPayload(t, tr)
			writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
			SendSeen(context.Background(), cfg, payload)

			head, tail := `{"type":"user","message":{"content":"`, `"}}`
			long := head + strings.Repeat("x", size-len(head)-len(tail)-1) + tail // with its line end: size
			writeLines(t, tr, long, `{"type":"user","message":{"content":"(hero-msg:`+idB+`)"}}`)
			for range 4 {
				SendSeen(context.Background(), cfg, payload)
			}
			assert.Equal(t, [][]string{{seenURLPath, "s1", idA}, {seenURLPath, "s1", idB}}, *got)
		})
	}
}

// The hub takes 100 ids at once. All of them are told, and when a later request fails the
// next event sends all of them again.
func TestSendSeen_MoreThanOneRequestTakes(t *testing.T) {
	var sizes []int
	told := map[string]bool{}
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IDs []string `json:"ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		sizes = append(sizes, len(in.IDs))
		if fail && len(sizes) == 2 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		for _, id := range in.IDs {
			told[id] = true
		}
	}))
	t.Cleanup(srv.Close)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	for i := range seenMaxIDs + 1 {
		writeLines(t, tr, fmt.Sprintf(`{"type":"user","message":{"content":"(hero-msg:%024x)"}}`, i))
	}

	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	require.Equal(t, []int{seenMaxIDs, 1}, sizes)
	require.Len(t, told, seenMaxIDs)
	require.Zero(t, readOffset(offsetFile(cfg, "s1")), "the position stays where the scan began")

	fail = false
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Equal(t, []int{seenMaxIDs, 1, seenMaxIDs, 1}, sizes)
	assert.Len(t, told, seenMaxIDs+1)
}

// The children of two events overlap, and the older one saves its position last. The ids are
// sent once more, which the hub ignores, and the position moves on again.
func TestSendSeen_AnOlderChildSavesLast(t *testing.T) {
	srv, got := seenServer(t, http.StatusOK)
	cfg := testCfg(t, srv.URL)
	tr := filepath.Join(t.TempDir(), "t.jsonl")
	state := offsetFile(cfg, "s1")
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idA+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	older := readOffset(state)
	saved, err := os.ReadFile(state) //nolint:gosec // a file of the test
	require.NoError(t, err)
	writeLines(t, tr, `{"type":"user","message":{"content":"(hero-msg:`+idB+`)"}}`)
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	newer := readOffset(state)
	require.Greater(t, newer, older)

	require.NoError(t, os.WriteFile(state, saved, 0o600))
	SendSeen(context.Background(), cfg, seenPayload(t, tr))
	assert.Equal(t, newer, readOffset(state))
	require.Len(t, *got, 3)
	assert.Equal(t, []string{seenURLPath, "s1", idB}, (*got)[2])
}
