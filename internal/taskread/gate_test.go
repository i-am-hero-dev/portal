package taskread_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// What keeps a task from a new run, by its text, its reading and its tier.
func TestCheck_Holds(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(r *rig)
		want string
	}{
		"nobody read it":       {func(*rig) {}, "nobody has read its text yet, and it has to be read before the work. Call start_review with kind task"},
		"a status is no work":  {func(r *rig) { r.task.Status = model.StatusInProgress }, "nobody has read its text yet"},
		"a tier that needs it": {func(r *rig) { r.task.Tier = predicted("runtime", false) }, "nobody has read its text yet"},
		"the tier of a reader lets no other text go": {func(r *rig) {
			r.task.Tier = predicted("fix", true)
		}, "nobody has read its text yet"},
		"the text changed": {func(r *rig) {
			r.task.Reading = r.read(model.ReadingReady)
			r.task.Description = "another scope"
		}, "changed after they were read"},
		"being read": {func(r *rig) { r.task.Reading = r.read("") }, "session codex-reader is reading its text"},
		"a guess does not overrule the reader at work": {func(r *rig) {
			r.task.Reading, r.task.Tier = r.read(""), predicted("fix", false)
		}, "is reading its text"},
		"a guess does not overrule a back": {func(r *rig) {
			r.task.Reading, r.task.Tier = r.read(model.ReadingBack), predicted("fix", false)
		}, "sent it back"},
		"a back and a new text": {func(r *rig) {
			r.task.Reading, r.task.Tier = r.read(model.ReadingBack), predicted("fix", false)
			r.task.Description = "with the points settled"
		}, "changed after they were read"},
		"nobody could": {func(r *rig) {
			r.task.Reading = r.ended("no computer of yours is on", true)
		}, "nobody could: no computer of yours is on"},
		"ended by hand": {func(r *rig) {
			r.task.Reading = r.ended("somebody ended it", false)
		}, "the reading of its text was ended: somebody ended it"},
		"no answer in time": {func(r *rig) {
			r.task.Reading = r.read("")
			r.task.Reading.ExpiresAt = utc.Now().Add(-time.Minute)
		}, "gave no answer in time"},
		"a saved back ran out": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.read("")
			r.task.Reading.SentBack, r.task.Reading.ExpiresAt = true, utc.Now().Add(-time.Minute)
		}, "gave no answer in time"},
		"a back stays open over a reading that could not start": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.ended("no computer of yours is on", true)
			r.task.Reading.SentBack = true
		}, "nobody could: no computer of yours is on"},
		"ended after a back": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.ended("somebody ended it", false)
			r.task.Reading.SentBack = true
		}, "somebody ended it"},
		"running while the set changes": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.read("")
		}, "is reading its text"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.set(r)
			_, err := r.svc.Check(t.Context(), r.task, "")
			require.ErrorContains(t, err, c.want)
		})
	}
}

// ended is a reading that takes no answer any more.
func (r *rig) ended(why string, noReader bool) *model.Reading {
	x := r.read("")
	x.Ended, x.NoReader, x.ExpiresAt = why, noReader, utc.Now().Add(-time.Minute)
	return x
}

// What lets a task go, and what the hand-out then says about a reading that it skipped.
func TestCheck_Passes(t *testing.T) {
	skip := func(tier, from string) *model.ReadingSkip {
		return &model.ReadingSkip{Tier: tier, From: from, Version: "v1"}
	}
	worked := func(set func(*model.Task)) func(*rig) { return func(r *rig) { set(r.task) } }
	for name, c := range map[string]struct {
		set     func(r *rig)
		skipped *model.ReadingSkip
		note    string
	}{
		"no orchestrator":  {func(r *rig) { r.on = false }, nil, ""},
		"claimed before":   {worked(func(x *model.Task) { x.ClaimStarts = []model.ClaimStart{{ByID: "tok"}} }), nil, ""},
		"in the claim log": {worked(func(x *model.Task) { x.ClaimLog = []model.ClaimEvent{{ByID: "tok"}} }), nil, ""},
		"handed out before": {worked(func(x *model.Task) {
			x.FirstHandOut, x.Tier = &model.HandedOut{}, predicted("runtime", false)
		}), nil, ""},
		"read": {func(r *rig) { r.task.Reading = r.read(model.ReadingReady) }, nil, ""},
		"ready is no skip": {func(r *rig) {
			r.task.Reading, r.task.Tier = r.read(model.ReadingReady), predicted("fix", true)
		}, nil, ""},
		"a predicted tier": {worked(func(x *model.Task) { x.Tier = predicted("fix", false) }), skip("fix", tasktier.FromPredicted), "passed by tier fix (predicted)"},
		"the owner's tier over a back": {func(r *rig) {
			r.task.Reading, r.task.Tier = r.read(model.ReadingBack), &tasktier.Values{Owner: "fix"}
		}, skip("fix", tasktier.FromOwner), "passed by tier fix (set by the owner)"},
		"the set changed without a reader": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.ended("no computer of yours is on", true)
		}, skip("runtime", tasktier.FromPredicted), "passed by tier runtime (predicted)"},
		"the set changed and no answer came": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.ended("somebody ended it", false)
		}, skip("runtime", tasktier.FromPredicted), "passed by tier runtime (predicted)"},
		"the set changed and it ran out": {func(r *rig) {
			r.exempt, r.task.Tier = true, predicted("runtime", false)
			r.task.Reading = r.read("")
			r.task.Reading.ExpiresAt = utc.Now().Add(-time.Minute)
		}, skip("runtime", tasktier.FromPredicted), "passed by tier runtime (predicted)"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.set(r)
			p, err := r.svc.Check(t.Context(), r.task, "")
			require.NoError(t, err)
			assert.Equal(t, c.skipped, p.Skipped)
			assert.Contains(t, p.Note, c.note)
			assert.Nil(t, p.Settle)
		})
	}
}

// The outcome holds for a text, so it holds again when that text is back. The session
// that let it pass gets no work of it.
func TestCheck_TheTextThatWasReadAndItsReader(t *testing.T) {
	r := newRig(t)
	r.task.Reading = r.read(model.ReadingReady)
	r.task.Description = "two"
	_, err := r.svc.ForSession(t.Context(), r.task, "s-codex")
	require.ErrorContains(t, err, "changed after they were read")
	r.task.Description = "the scope"
	_, err = r.svc.ForSession(t.Context(), r.task, "s-codex")
	require.NoError(t, err)
	_, err = r.svc.ForSession(t.Context(), r.task, "codex-reader")
	require.ErrorIs(t, err, taskread.ErrOwnReader)
	assert.ErrorContains(t, err, "another session does the work")
}

// A text that was sent back gets a run nothing and a session the step to settle it, unless
// a question waits.
func TestCheck_ASentBackText(t *testing.T) {
	r := newRig(t)
	r.task.Reading = r.read(model.ReadingBack)
	_, err := r.svc.Check(t.Context(), r.task, "")
	require.ErrorContains(t, err, "assign_task gives a session that step")

	p, err := r.svc.ForSession(t.Context(), r.task, "s-codex")
	require.NoError(t, err)
	require.NotNil(t, p.Settle)
	assert.Equal(t, r.task.Reading.ID, *p.Settle)
	said := taskread.SettleText(r.task, *p.Settle)
	assert.Contains(t, said, "is its text, not the work")
	assert.Contains(t, said, p.Settle.Hex())

	r.task.Questions = []model.Question{{ID: "Q1", Text: "Which of the two?"}}
	_, err = r.svc.ForSession(t.Context(), r.task, "s-codex")
	require.ErrorContains(t, err, "waits for the answer to its open question")
}

func TestHandedOut_KeepsWhySkipped(t *testing.T) {
	r := newRig(t)
	skipped := &model.ReadingSkip{Tier: "fix"}
	away := errors.New("the database is away")
	r.readings.EXPECT().HandedOut(t.Context(), r.task.ID, skipped).Return(away).Once()
	require.ErrorIs(t, r.svc.HandedOut(t.Context(), r.task, taskread.Pass{Skipped: skipped}), away)
}
