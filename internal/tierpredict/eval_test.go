//go:build tiereval

package tierpredict

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/evals"
	anthropicclient "iamhero.dev/internal/llm/anthropic"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// TestEval_AgreementWithOwnerLabels runs the predictor's model step over the
// owner's labelled tasks and prints agreement per tier and overall.
//
// It needs the task text, which is never stored in the repo: TIER_EVAL_TASKS
// is the path of a JSON file outside the repo, an array of
// {"key","title","description","scenarios":[{"id","text"}]} read from the
// database at run time. ANTHROPIC_API_KEY pays for the calls (one per task,
// plus retries). Run:
//
//	TIER_EVAL_TASKS=/path/tasks.json go test -tags=tiereval -run TestEval -v ./internal/tierpredict/
func TestEval_AgreementWithOwnerLabels(t *testing.T) {
	path, key := os.Getenv("TIER_EVAL_TASKS"), os.Getenv("ANTHROPIC_API_KEY")
	if path == "" || key == "" {
		t.Skip("TIER_EVAL_TASKS and ANTHROPIC_API_KEY are required")
	}
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var rows []struct {
		Key, Title, Description string
		Scenarios               []struct{ ID, Text string }
	}
	require.NoError(t, json.Unmarshal(raw, &rows))
	var file struct {
		Labels []struct {
			TaskKey string `json:"task_key"`
			Tier    string `json:"tier"`
		} `json:"labels"`
	}
	require.NoError(t, json.Unmarshal(evals.TierLabels, &file))
	want := map[string]string{}
	for _, l := range file.Labels {
		want[l.TaskKey] = l.Tier
	}

	p := &Predictor{LLM: anthropicclient.New(key, zap.NewNop()), Log: zap.NewNop()}
	set := tasktier.Builtin()
	type tally struct{ n, agree int }
	per, all := map[string]*tally{}, tally{}
	var inTok, outTok int64
	var skipped, split, failed, confusion []string
	for _, r := range rows {
		label, ok := want[r.Key]
		if !ok {
			continue
		}
		tk := &taskmodel.Task{Key: r.Key, Title: r.Title, Description: r.Description}
		for _, s := range r.Scenarios {
			tk.Scenarios = append(tk.Scenarios, taskmodel.Scenario{ID: s.ID, Text: s.Text})
		}
		c, err := p.Classify(context.Background(), tk, set)
		if c != nil {
			inTok, outTok = inTok+c.InTok, outTok+c.OutTok
		}
		switch {
		case err != nil:
			failed = append(failed, r.Key)
		case c.Skipped != "":
			skipped = append(skipped, r.Key)
		case c.Answer.Tier == "":
			split = append(split, r.Key+"("+label+")")
		default:
			tl := per[label]
			if tl == nil {
				tl = &tally{}
				per[label] = tl
			}
			tl.n++
			all.n++
			if c.Answer.Tier == label {
				tl.agree++
				all.agree++
			} else {
				confusion = append(confusion, fmt.Sprintf("%s: labelled %s, predicted %s", r.Key, label, c.Answer.Tier))
			}
		}
	}
	names := make([]string, 0, len(per))
	for n := range per {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	fmt.Fprintf(&b, "\nlabelled tasks with text: %d of %d labels\n", len(rows), len(want))
	for _, n := range names {
		fmt.Fprintf(&b, "  %-10s %2d of %2d agree\n", n, per[n].agree, per[n].n)
	}
	fmt.Fprintf(&b, "overall    %d of %d agree (single-tier answers)\n", all.agree, all.n)
	fmt.Fprintf(&b, "split proposed (no single tier): %d %v\nskipped by the rules: %d %v\nmodel failed: %d %v\n", len(split), split, len(skipped), skipped, len(failed), failed)
	fmt.Fprintf(&b, "tokens: %d in / %d out (%s)\n", inTok, outTok, Model)
	sort.Strings(confusion)
	fmt.Fprintf(&b, "disagreements:\n  %s\n", strings.Join(confusion, "\n  "))
	t.Log(b.String())
}
