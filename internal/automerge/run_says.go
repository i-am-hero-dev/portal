package automerge

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/prci/runsays"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// saysRead is how long the read of what a run says may take.
const saysRead = 15 * time.Second

// runSays is what the red check of d says of its run, as sentences after the advice to the
// author: what failed, and which shared test server did not start. It only informs: "" when
// it cannot be read, or when no task goes back for it.
func (a *Activity) runSays(ctx context.Context, repo Repo, t *taskmodel.Task, d *Decision) string {
	if d.Action != ActionFail || d.run == 0 || t.WorkStatus() != taskmodel.StatusReview {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, saysRead)
	defer cancel()
	said, err := repo.Says(ctx, d.run)
	if err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: the task is not told what the run says", zap.String("task", t.Key), zap.Int64("check", d.run), zap.Error(err))
		return ""
	}
	return sentences(&said)
}

// sentences puts the names of tests, which the branch chose, as code.
func sentences(s *runsays.Said) string {
	var b strings.Builder
	if s.Failed != "" {
		b.WriteString(". Failed first: " + asCode(s.Failed))
	}
	if len(s.Others) > 0 {
		names := make([]string, len(s.Others))
		for i, n := range s.Others {
			names[i] = asCode(n)
		}
		b.WriteString(". Failed too: " + strings.Join(names, ", "))
		if s.More > 0 {
			fmt.Fprintf(&b, " and %d more", s.More)
		}
	}
	if len(s.Missing) > 0 {
		b.WriteString(". The shared " + strings.Join(s.Missing, " and ") + " of that run did not start, which is a fault of the CI machine: look there first")
	}
	return b.String()
}

func asCode(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }
