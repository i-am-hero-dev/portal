//go:build realmodel

package taskreview

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	anthropicclient "iamhero.dev/internal/llm/anthropic"
	"iamhero.dev/pkg/tenant"
)

// realCase is one task of a replay fixture: what the agent wrote and what the
// owner decided about it ("cancelled" or "kept").
type realCase struct {
	Key         string `json:"key"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Owner       string `json:"owner"`
	OwnerReason string `json:"owner_reason"`
}

// TestReplay_RealModel runs the production prompt and the production model
// over tasks the owner already decided on, and prints the verdict next to the
// owner's decision. It is not part of any normal run: it needs the build tag
// realmodel, a key in ANTHROPIC_API_KEY, and a directory in REPLAY_DIR with
// prd.md and tasks.json (the fixture holds a real project, so it is kept
// outside the repository). REPLAY_RUNS (default 2) asks each task that many
// times, to show how stable the verdict is.
func TestReplay_RealModel(t *testing.T) {
	key, dir := os.Getenv("ANTHROPIC_API_KEY"), os.Getenv("REPLAY_DIR")
	if key == "" || dir == "" {
		t.Skip("ANTHROPIC_API_KEY and REPLAY_DIR are required")
	}
	prd, err := os.ReadFile(dir + "/prd.md")
	require.NoError(t, err)
	raw, err := os.ReadFile(dir + "/tasks.json")
	require.NoError(t, err)
	var cases []realCase
	require.NoError(t, json.Unmarshal(raw, &cases))
	runs := 2
	if v := os.Getenv("REPLAY_RUNS"); v != "" {
		_, err = fmt.Sscanf(v, "%d", &runs)
		require.NoError(t, err)
	}

	var rows []string
	for _, c := range cases {
		verdicts := []string{}
		reason := ""
		for i := 0; i < runs; i++ {
			w := newWorld()
			w.proj.PRD = string(prd)
			w.t.Key, w.t.Title, w.t.Description = c.Key, c.Title, c.Description
			rv := w.reviewer()
			rv.LLM = anthropicclient.New(key, zap.NewNop())
			require.NoError(t, rv.Run(tenant.Set(context.Background(), "t1"), w.input()), c.Key)
			verdicts = append(verdicts, w.t.PRDReview.State+"/"+w.t.Status)
			if i == 0 {
				reason = w.t.PRDReview.Reason
			}
		}
		rows = append(rows, fmt.Sprintf("%s | %s | owner: %s | model: %s | %s", c.Key, c.Title, c.Owner, strings.Join(verdicts, ", "), reason))
	}
	out := strings.Join(rows, "\n")
	t.Log("\n" + out)
	if path := os.Getenv("REPLAY_OUT"); path != "" {
		require.NoError(t, os.WriteFile(path, []byte(out+"\n"), 0o600))
	}
}
