package runnercli

import (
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

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// The review of a task with more decisions than one message can hold still
// starts, and its reviewer can get to all of them.
func TestLease_ALongHistoryOfDecisions(t *testing.T) {
	const n = 60
	sent := proto.Run{ID: "65f0c0a1", TaskKey: "DEMO-1", Repos: []string{"acme/shop"}, ReviewTasks: []string{"DEMO-1"}, ReviewCommit: "2222222222", TaskData: "the text"}
	long := strings.Repeat("word ", 1980)
	for i := range n {
		sent.ReviewAgreed = append(sent.ReviewAgreed, model.AgreedDecision{Comments: []model.DecisionComment{
			{ID: fmt.Sprintf("asked%d", i), By: "bob", Model: "Claude", Text: fmt.Sprintf("Races go to DEMO-%d. %s end%d.", 100+i, long, i)},
			{ID: fmt.Sprintf("agreed%d", i), By: "carol", Model: "Codex", Text: "Agree. " + long},
		}})
	}
	body, err := json.Marshal(sent)
	require.NoError(t, err)
	require.Greater(t, len(body), 1<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body) //nolint:errcheck // the test reads it back
	}))
	defer srv.Close()

	r, err := NewClient(srv.URL, "t").Lease(t.Context(), false)
	require.NoError(t, err)
	require.Len(t, r.ReviewAgreed, n)
	dir := t.TempDir()
	require.NoError(t, saveAgreed(r, dir))

	p := codexPrompt(r)
	assert.Less(t, len(p), 300_000, "Codex refuses a message above 1<<20")
	assert.Contains(t, p, "is whole in the file settled-decisions.md in your folder")
	for i := range n {
		assert.Contains(t, p, fmt.Sprintf("Comment asked%d by bob (Claude), 0001-01-01T00:00:00Z [cut]:\n> Races go to DEMO-%d. word", i, 100+i))
	}
	assert.Contains(t, p, "the text", "the task data still follows")

	whole, err := os.ReadFile(filepath.Join(dir, "settled-decisions.md"))
	require.NoError(t, err)
	assert.Contains(t, string(whole), "end0.\n")
	assert.Contains(t, string(whole), "end59.\n")
	assert.NotContains(t, string(whole), "[cut]")
}

func TestSaveAgreed_ShortOnesStayInThePrompt(t *testing.T) {
	r := &proto.Run{ReviewAgreed: []model.AgreedDecision{{Comments: []model.DecisionComment{{ID: "a", Text: "Agree"}}}}}
	dir := t.TempDir()
	require.NoError(t, saveAgreed(r, dir))
	assert.Empty(t, r.AgreedFile)
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Empty(t, files)
}
