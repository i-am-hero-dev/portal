package service

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A review that is started from the comments of its task, and then waits while the
// description is edited once more: the notice follows the back in force, also when the
// whole commit is read again and when another reviewer than Codex gave the back.
func TestStart_TheNoticeFollowsEveryBack(t *testing.T) {
	t.Parallel()
	const codex, claude, before = "tok#codex-run-1", "tok#claude-run-1", "ffffffff"
	start := utc.Now().Add(-time.Hour)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	said := func(who, verdict, sha string, started time.Time) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: who, CreatedAt: started.Add(time.Minute), Review: &taskmodel.Review{Verdict: verdict, SHA: sha, StartedAt: started}}
	}
	sent := func(who, sha string, started time.Time) *taskmodel.Comment {
		return said(who, taskmodel.ReviewBack, sha, started)
	}
	edited, again := at(10), at(30) // before the start of this review, and while it waits
	for name, tc := range map[string]struct {
		comments []*taskmodel.Comment
		waited   bool // an edit in the queue too
		earlier  bool // the review follows up on the points of a back
		want     time.Time
	}{
		"the same commit again":           {comments: []*taskmodel.Comment{sent(codex, reviewedSHA, start)}, waited: true, want: again},
		"the same commit, one edit":       {comments: []*taskmodel.Comment{sent(codex, reviewedSHA, start)}, want: edited},
		"the same commit, no edit since":  {comments: []*taskmodel.Comment{sent(codex, reviewedSHA, at(20))}},
		"a back of Claude":                {comments: []*taskmodel.Comment{sent(claude, before, start)}, waited: true, want: again},
		"a back of Claude, no edit since": {comments: []*taskmodel.Comment{sent(claude, before, at(20))}},
		"a back of Codex":                 {comments: []*taskmodel.Comment{sent(codex, before, start)}, earlier: true, want: edited},
		"both, an edit between them":      {comments: []*taskmodel.Comment{sent(codex, before, start), sent(claude, before, at(20))}, earlier: true, want: edited},
		"an ok after the back":            {comments: []*taskmodel.Comment{sent(claude, before, start), said(codex, taskmodel.ReviewOK, "eeeeeeee", at(5))}, waited: true},
		"a first review":                  {waited: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, d, st, _, in := commitSetup(t)
			in.Task.Description = "text of the start"
			d.comments[in.Task.ID] = tc.comments
			require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), in))
			job := st.run.CommitReview
			assert.Equal(t, tc.earlier, job.Earlier != nil, "how much is read does not change")

			now := *in.Task
			tasks := func() *editingTasks {
				task := now
				e := &editingTasks{t: &task, changes: []*taskmodel.DescriptionChange{{ChangedAt: edited, Current: task.Description}}}
				if tc.waited {
					task.Description = "text of now"
					e.changes = append(e.changes, &taskmodel.DescriptionChange{ChangedAt: again, Current: task.Description})
				}
				return e
			}
			for path, get := range map[string]func(*editingTasks) *model.Run{
				"lease": func(e *editingTasks) *model.Run {
					r, err, _ := leaseReview(t, e, job)
					require.NoError(t, err)
					return r
				},
				"relaunch": func(e *editingTasks) *model.Run { return relaunchJob(t, e, job) },
			} {
				e := tasks()
				data := get(e).TaskData
				assert.Contains(t, data, e.t.Description, path)
				if tc.want.IsZero() {
					assert.NotContains(t, data, "was edited", path)
				} else {
					assert.Contains(t, data, "last at "+tc.want.UTC().Format(time.RFC3339), path)
				}
				e = tasks()
				e.histErr = errors.New("down")
				data = get(e).TaskData
				if job.BackAt.IsZero() {
					assert.NotContains(t, data, "It is not known", path)
					assert.Zero(t, e.histories, "nothing to look for")
				} else {
					assert.Contains(t, data, "It is not known whether", path)
				}
			}
		})
	}
}
