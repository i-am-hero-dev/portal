package automerge

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
)

// A look knows the commit of our merge. After any one of its reads of the record another
// look, which does not know the commit, finishes the merge. Then nobody can read GitHub
// any more: the commit is recorded all the same, and the task is told once.
func TestKeepMerged_AnotherFinishesAfterAnyRead(t *testing.T) {
	// The reads of each look after which it writes what it has just read.
	writesOf := map[string][]int{"report": {2}, "look": {3}, "attempt": {1, 2}}
	for name, look := range map[string]func(ctx context.Context, w *world) error{
		"report": func(ctx context.Context, w *world) error {
			if err := w.act.ReportUnreadable(ctx, w.in, "502"); err != nil && !reportWaits(err) {
				return err
			}
			return nil
		},
		"look": func(ctx context.Context, w *world) error {
			_, err := w.act.judge(ctx, w.in)
			return err
		},
		"attempt": func(ctx context.Context, w *world) error {
			judged, mine := okPR(), entryOf(model.AutoMergeMerging, w)
			mine.Attempt = bson.NewObjectID()
			if w.recs.rec.StartMerging(mine) != nil {
				return nil // finished before it could begin
			}
			_, err := w.act.prMoved(ctx, w.gh.repo, w.tasks.task, mine, &judged)
			return err
		},
	} {
		for _, live := range []bool{true, false} { // whether the call of our merge may still go on
			for read, came := 1, true; came; read++ {
				t.Run(fmt.Sprintf("%s, live %v, read %d", name, live, read), func(t *testing.T) {
					w, ctx, now := toFinish(t)
					if live && name != "attempt" {
						attempt := entryOf(model.AutoMergeMerging, w)
						attempt.Checks = 2
						w.recs.rec.SetAutoMerge(attempt)
					}
					came = false
					left := read
					w.recs.found = func() {
						if left--; left != 0 {
							return
						}
						came = true
						before := w.recs.version()
						_, err := w.act.finishMerged(ctx, w.in, w.tasks.task, "", 2)
						require.NoError(t, err)
						if slices.Contains(writesOf[name], read) {
							w.recs.stale(before)
						}
					}
					require.NoError(t, look(ctx, w))
					w.recs.found = nil

					*now = now.Add(3 * time.Minute)
					w.act.GitHub = &routedGitHub{repos: map[string]Repo{"alice/portal": readFailRepo{w.gh.repo}}}
					require.NoError(t, w.act.ReportUnreadable(ctx, w.in, "502"))
					assert.Equal(t, []string{saidMerged}, w.tasks.comments)
					assert.Empty(t, w.recs.rec.Finishes)
					hasMergeCommit(t, w)
				})
				require.Less(t, read, 50)
			}
		}
	}
}
