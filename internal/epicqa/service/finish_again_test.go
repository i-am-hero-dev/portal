package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestFinish_TheSecondRound(t *testing.T) {
	d := newDesk(t)
	defect, gap := "DEMO-1/defect/S1/empty-title-accepted", "DEMO-1/gap/S2/sort-order"
	r := checked(d.walking(), model.StateFound,
		keyed(defect, found(model.KindDefect, "owner", "S1", "empty-title-accepted")), keyed(gap, found(model.KindGap, "member", "S2", "sort-order")),
		keyed("DEMO-1/beyond/S1/export", found(model.KindBeyond, "owner", "S1", "export")))
	d.holds(r, r)
	d.merge(second)
	d.adds()
	d.queues("", nil)
	next := d.start()
	assert.Equal(t, 2, next.Number)
	assert.Equal(t, second, next.SHA)
	brief := d.briefs[0]
	assert.Len(t, mentions(brief, "look only for regressions", defect, gap), 3)
	assert.Empty(t, mentions(brief, "Walk every line", "DEMO-1/beyond"))

	res := walk(second, found(model.KindBeyond, "owner", "S1", "print"))
	res.Rechecks = []model.Recheck{{Key: defect, State: model.RecheckClosed, Evidence: "HTTP 422"}, {Key: gap, State: model.RecheckOpen, Evidence: "no order is said"}}
	d.reads(next)
	err := d.results.Finish(d.ctx, next.RunID, res)
	require.Equal(t, 422, errx.HTTPStatus(err), "a new idea in a later round")
	d.store.AssertNumberOfCalls(t, "End", 0) // the walker can put it right
	res.Findings = nil
	d.reads(next)
	wrote := d.ends(next, nil)
	require.NoError(t, d.results.Finish(d.ctx, next.RunID, res))
	assert.Equal(t, model.StateFound, wrote.State)
	assert.Equal(t, res.Rechecks, wrote.Rechecks)

	// The owner decides the gap: the contract is another, the commit is not.
	again := with(checked(next, model.StateFound), func(c *model.Round) { c.Rechecks = res.Rechecks })
	require.Len(t, again.StillOpen(), 1)
	assert.Equal(t, gap, again.StillOpen()[0].Key)
	d.holds(again, again)
	at := utc.Now()
	d.epic.Questions = append(d.epic.Questions, taskmodel.Question{ID: "Q2", Gap: gap, Text: "Which order?", Answer: "By name.", AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &at})
	d.adds()
	d.queues("", nil)
	last := d.start()
	assert.Equal(t, 3, last.Number)
	assert.Contains(t, d.briefs[1], "The owner decided it: Q2.")
	res = walk(second)
	res.Rechecks = []model.Recheck{{Key: gap, State: model.RecheckClosed, Evidence: "sorted by name"}}
	d.reads(last)
	wrote = d.ends(last, nil)
	require.NoError(t, d.results.Finish(d.ctx, last.RunID, res))
	assert.Equal(t, model.StatePassed, wrote.State)
}

func TestFinish_TheAnswerWasLost(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	defect := found(model.KindDefect, "owner", "S1", "empty-title-accepted")
	res := walk(first, defect)
	d.reads(r)
	wrote := d.ends(r, nil)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, res))
	assert.Len(t, wrote.Walked, 2)
	kept := checked(r, model.StateFound, keyed("DEMO-1/defect/S1/empty-title-accepted", defect))
	assert.Equal(t, kept.Findings, wrote.Findings)
	assert.Equal(t, kept.Walked, wrote.Walked)
	d.reads(kept)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, res))
	d.reads(kept)
	other := walk(first, found(model.KindDefect, "owner", "S1", "list-is-empty"))
	require.ErrorIs(t, d.results.Finish(d.ctx, r.RunID, other), epicqa.ErrOver, "another result is not taken for it")
	d.merge(second)
	d.reads(kept)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, res), "taken before the merge")
	d.store.AssertNumberOfCalls(t, "End", 1)

	next := d.walking()
	noApp := &model.Result{NotRun: "member could not sign in"}
	d.reads(next)
	wrote = d.ends(next, nil)
	require.NoError(t, d.results.Finish(d.ctx, next.RunID, noApp))
	assert.Equal(t, model.End{State: model.StateNotRun, Reason: "member could not sign in", Posted: true}, *wrote)
	d.reads(with(notRun(next, wrote.Reason), func(c *model.Round) { c.Posted = true }))
	require.NoError(t, d.results.Finish(d.ctx, next.RunID, noApp))
}

func TestFinish_ALateResult(t *testing.T) {
	d := newDesk(t)
	old := d.walking()
	d.holds(old, nil)
	lost, wrote := d.loses(old)
	require.Equal(t, old.ID, d.start().ID)
	assert.Equal(t, gone, wrote.Reason)
	d.adds()
	d.queues("", nil)
	next := d.start()
	assert.Equal(t, 2, next.Number)
	assert.Equal(t, 0, next.After, "nothing was checked yet")

	for _, res := range []*model.Result{walk(first), {NotRun: "no app"}} {
		d.reads(lost)
		require.ErrorIs(t, d.results.Finish(d.ctx, old.RunID, res), epicqa.ErrOver)
	}
	d.store.AssertNumberOfCalls(t, "End", 1) // neither round is touched
	nobodys := bson.NewObjectID()
	d.store.EXPECT().ByRun(ofAlice, nobodys).Return(nil, epicqa.ErrNotFound).Once()
	require.ErrorIs(t, d.results.Finish(d.ctx, nobodys, walk(first)), epicqa.ErrNotFound)
}
