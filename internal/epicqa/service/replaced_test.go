package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestFinish_AReplacedBuild(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.reads(r)
	got := d.ends(r, nil)
	bad := walk(second, found(model.KindDefect, "owner", "S1", "empty-title-accepted"))
	bad.Walked = nil // sending it again complete would not help
	for i, res := range []*model.Result{bad, bad, walk(first)} {
		if i > 0 {
			d.reads(with(stale(r, got.Reason), func(c *model.Round) { c.Built = got.Built }))
		}
		err := d.results.Finish(d.ctx, r.RunID, res)
		require.ErrorIs(t, err, epicqa.ErrStale)
		assert.Equal(t, 409, errx.HTTPStatus(err))
		require.ErrorContains(t, err, "the app was built at "+second)
		assert.NotContains(t, err.Error(), "subtask", "the contract is the same")
	}
	d.store.AssertNumberOfCalls(t, "End", 1)
	assert.Equal(t, model.StateStale, got.State)
	assert.Equal(t, "the app was built at "+second+" and the round is about "+first, got.Reason)
	assert.Empty(t, got.Findings)
	assert.Empty(t, got.Walked)
	assert.False(t, got.Posted)
}

func TestFinish_ANewerCommit(t *testing.T) {
	commit := func(change func(*deliverymodel.Commit)) deliverymodel.Commit {
		c := deliverymodel.Commit{Repo: "acme/shop", SHA: second, OnDefault: true, At: utc.Now().Add(time.Minute)}
		if change != nil {
			change(&c)
		}
		return c
	}
	of := func(id bson.ObjectID) deliverymodel.Delivery {
		return deliverymodel.Delivery{TaskID: id, Commits: []deliverymodel.Commit{commit(nil)}}
	}
	for name, c := range map[string]struct {
		land  func(*desk)
		fresh bool
	}{
		"of a subtask":         {func(d *desk) { d.merge(second) }, false},
		"of the other subtask": {func(d *desk) { d.others = append(d.others, of(d.subs[1].ID)) }, false},
		"of the epic itself":   {func(d *desk) { d.others = append(d.others, of(d.epic.ID)) }, false},
		"in another repo": {func(d *desk) {
			d.landed = append(d.landed, commit(func(c *deliverymodel.Commit) { c.Repo = "acme/site" }))
		}, true},
		"only on a branch": {func(d *desk) {
			d.landed = append(d.landed, commit(func(c *deliverymodel.Commit) { c.OnDefault = false }))
		}, true},
		"only names the task":  {func(d *desk) { d.landed = append(d.landed, commit(func(c *deliverymodel.Commit) { c.Mention = true })) }, true},
		"of a cancelled one":   {func(d *desk) { d.others = append(d.others, of(d.subs[2].ID)) }, true},
		"of another task":      {func(d *desk) { d.others = append(d.others, of(bson.NewObjectID())) }, true},
		"the records are gone": {func(d *desk) { d.landed = nil }, true},
	} {
		for _, form := range []string{"complete", "with a fault"} {
			t.Run(name+", "+form, func(t *testing.T) {
				d := newDesk(t)
				d.subs = append(d.subs, &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-4", Status: taskmodel.StatusCancelled})
				r := d.walking()
				c.land(d)
				res := walk(first, found(model.KindDefect, "owner", "S1", "empty-title-accepted"))
				if form == "with a fault" {
					res.Findings[0].Kind = "bug"
				}
				d.reads(r)
				var got *model.End // none is expected for a fault that the walker can put right
				if !c.fresh || form == "complete" {
					got = d.ends(r, nil)
				}
				err := d.results.Finish(d.ctx, r.RunID, res)
				switch {
				case !c.fresh:
					require.ErrorIs(t, err, epicqa.ErrStale)
					assert.Equal(t, model.StateStale, got.State)
					assert.True(t, strings.HasPrefix(got.Reason, "a newer commit of the epic, "+second), got.Reason)
					assert.Empty(t, got.Findings)
				case form == "complete":
					require.NoError(t, err)
					assert.Len(t, got.Findings, 1)
				default:
					assert.Equal(t, 422, errx.HTTPStatus(err))
				}
			})
		}
	}
}

// Not knowing what landed is no reason to take a result, and none to lose it.
func TestFinish_TheMergesCannotBeRead(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.away = errDown
	d.reads(r)
	require.ErrorIs(t, d.results.Finish(d.ctx, r.RunID, walk(first)), errDown)
	d.store.AssertNumberOfCalls(t, "End", 0) // the round still walks
	d.reads(r)
	wrote := d.ends(r, nil)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first)))
	assert.Equal(t, model.StatePassed, wrote.State)
}

// Somebody else ends the round after this result was read against it: the answer is about
// the round as it is read again.
func TestFinish_AnotherOneEndsItFirst(t *testing.T) {
	gap := found(model.KindGap, "member", "S2", "sort-order")
	for name, c := range map[string]struct {
		first func(*model.Round) *model.Round
		want  error
	}{
		"the same result": {func(r *model.Round) *model.Round {
			return checked(r, model.StateFound, keyed("DEMO-1/gap/S2/sort-order", gap))
		}, nil},
		"another result":   {func(r *model.Round) *model.Round { return checked(r, model.StatePassed) }, epicqa.ErrOver},
		"the run was over": {func(r *model.Round) *model.Round { return notRun(r, gone) }, epicqa.ErrOver},
		"with another build": {func(r *model.Round) *model.Round {
			return with(stale(r, "the app was built at "+second+" and the round is about "+first), func(c *model.Round) { c.Built = second })
		}, epicqa.ErrStale},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			r := d.walking()
			d.reads(r)
			d.endsTooLate(r)
			d.reads(c.first(r))
			if err := d.results.Finish(d.ctx, r.RunID, walk(first, gap)); c.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, c.want)
			}
		})
	}
}

func TestFinish_AGapIsStoredWithItsQuestion(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	gap := found(model.KindGap, "member", "S2", "sort-order")
	gap.Question, gap.Proposal = strings.Repeat("ї", 300), strings.Repeat("є", 300)
	d.reads(r)
	wrote := d.ends(r, nil)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first, gap)))
	require.Len(t, wrote.Findings, 1)
	assert.Equal(t, []string{gap.Question, gap.Proposal}, []string{wrote.Findings[0].Question, wrote.Findings[0].Proposal})
	kept := checked(r, model.StateFound, keyed("DEMO-1/gap/S2/sort-order", gap))
	assert.Equal(t, kept.Findings, wrote.Findings)
	d.reads(kept)
	require.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first, gap)), "the same once more")
	for _, change := range []func(*model.Finding){func(f *model.Finding) { f.Question = "Which order?" }, func(f *model.Finding) { f.Proposal = "By date." }} {
		other := gap
		change(&other)
		d.reads(kept)
		require.ErrorIs(t, d.results.Finish(d.ctx, r.RunID, walk(first, other)), epicqa.ErrOver)
	}
	d.store.AssertNumberOfCalls(t, "End", 1)
}
