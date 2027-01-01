package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestFinish_FourKindsAsTwoRoles(t *testing.T) {
	d := newDesk(t)
	d.comments = []*taskmodel.Comment{
		{ID: bson.NewObjectID(), Type: taskmodel.CommentReport, Body: "REPORT-TEXT", Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}},
		{ID: bson.NewObjectID(), Type: taskmodel.CommentReview, Body: "REVIEW-TEXT", Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK}},
		{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "user", Body: "**Currency** Euro only."},
	}
	kept := d.adds()
	d.queues("", nil)
	r := d.start()
	assert.Equal(t, r, kept, "the round is stored as it is returned")
	assert.Equal(t, first, r.SHA)
	same := with(d.walking(), func(c *model.Round) { c.ID, c.RunID, c.CreatedAt = kept.ID, kept.RunID, kept.CreatedAt })
	assert.Equal(t, same, kept, "the round that the other tests begin with is the one that is stored")
	assert.Equal(t, "claude-sonnet-5-6", r.Walker, "Opus and Codex had a part")
	require.Len(t, d.briefs, 1)
	assert.Len(t, mentions(d.briefs[0], "People keep a price list.", "Answer: The owner alone.", "Euro only.", "an empty title is refused", "- owner\n", "- member\n"), 6)
	assert.Empty(t, mentions(d.briefs[0], "REPORT-TEXT", "REVIEW-TEXT", first, "DEMO-2", "/demo"), "the contract and the roles, nothing of the build")

	d.reads(kept)
	got := d.ends(r, nil)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first,
		found(model.KindDefect, "owner", "S1", "empty-title-accepted"), found(model.KindGap, "member", "S2", "sort-order"),
		found(model.KindBeyond, "member", "description", "export"), found(model.KindNoise, "owner", "Q1", "slow-first-page"))))
	assert.Equal(t, model.StateFound, got.State)
	assert.True(t, got.Posted)
	assert.Equal(t, model.Freeze(d.epic, d.comments, d.subs), kept.Contract)
	require.Len(t, got.Findings, 4)
	keys := make([]string, 0, 4)
	for _, f := range got.Findings {
		keys = append(keys, f.Key)
		for _, s := range []string{f.Role, f.Step, f.Item, f.Evidence, f.Caught} {
			assert.NotEmpty(t, s)
		}
	}
	assert.Equal(t, []string{"DEMO-1/defect/S1/empty-title-accepted", "DEMO-1/gap/S2/sort-order", "DEMO-1/beyond/description/export", "DEMO-1/noise/Q1/slow-first-page"}, keys)
}

func TestFinish_StaleContract(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*desk)
		fresh  bool
	}{
		"a decision changes": {func(d *desk) { d.epic.Questions[0].Answer = "Everybody." }, false},
		"a decision is added": {func(d *desk) {
			d.comments = append(d.comments, &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "user", Body: "**Currency** Euro only."})
		}, false},
		"the description changes": {func(d *desk) { d.epic.Description += " And a stock list." }, false},
		"a scenario goes away":    {func(d *desk) { d.epic.Scenarios = d.epic.Scenarios[:1] }, false},
		"a subtask is reopened":   {func(d *desk) { move(d.subs[0], taskmodel.StatusTodo) }, false},
		"reopened and done again": {func(d *desk) { move(d.subs[0], taskmodel.StatusTodo); move(d.subs[0], taskmodel.StatusDone) }, false},
		"a subtask is added": {func(d *desk) {
			d.subs = append(d.subs, &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-4", Status: taskmodel.StatusTodo})
		}, false},
		"changed and changed back": {func(d *desk) { d.epic.Title += "!"; d.epic.Title = "Price list" }, true},
		"only a report is written": {func(d *desk) {
			d.comments = append(d.comments, &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentReport, Body: "done"})
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			r := d.walking()
			c.change(d)
			res := walk(first, found(model.KindDefect, "owner", "S1", "empty-title-accepted"))
			res.NotRun = " " // no reason: it was walked
			d.reads(r)
			got := d.ends(r, nil)
			err := d.results.Finish(d.ctx, r.RunID, res)
			if c.fresh {
				require.NoError(t, err)
				assert.Len(t, got.Findings, 1)
				return
			}
			require.ErrorIs(t, err, epicqa.ErrStale)
			assert.Equal(t, model.StateStale, got.State)
			assert.Empty(t, got.Findings)
			assert.Equal(t, contractChanged, got.Reason)
			d.reads(stale(r, got.Reason))
			require.ErrorIs(t, d.results.Finish(d.ctx, r.RunID, res), epicqa.ErrStale, "posted again, and nothing is written")
		})
	}
}

func move(t *taskmodel.Task, to string) {
	t.Status = to
	t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{To: to})
}
