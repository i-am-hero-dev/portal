package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
)

// Each condition of the merge is shown for itself: one that passed stays on the card with
// its reason and link, also when a later one holds the head.
func TestGateCard_EachConditionForItself(t *testing.T) {
	t.Run("the head has its ok, a review of the tier is open", func(t *testing.T) {
		w, _ := scenarioWorld(t, "prod")
		w.act.Reviews = &fakeReviews{reaction.Hold{Why: "the security review of 1111111 is not done yet", HeadOK: true}}
		w.run(t)
		state, reason := w.gate(model.GateReviews)
		assert.Equal(t, model.GatePassed, state)
		assert.Contains(t, reason, "a review said ok to")
		state, reason = w.gate(model.GateTierReviews)
		assert.Equal(t, model.GateWaits, state)
		assert.Contains(t, reason, "security review")
		_, reason = w.gate(model.GateScenarios)
		assert.Equal(t, " later: S1", reason, "shown while the reviews hold it")
	})
	t.Run("no ok of the head yet", func(t *testing.T) {
		w, _ := scenarioWorld(t)
		w.act.Reviews = &fakeReviews{reaction.Hold{Why: "the review of 1111111 is not done yet"}}
		w.run(t)
		state, _ := w.gate(model.GateReviews)
		assert.Equal(t, model.GateWaits, state)
		state, _ = w.gate(model.GateTierReviews)
		assert.Equal(t, model.GateUnseen, state)
	})
	t.Run("green checks while GitHub computes whether it merges", func(t *testing.T) {
		w, _ := scenarioWorld(t)
		w.gh.repo.pr.MergeableState = "unknown"
		w.run(t)
		state, _ := w.gate(model.GatePull)
		assert.Equal(t, model.GateWaits, state)
		state, reason := w.gate(model.GateCI)
		assert.Equal(t, model.GatePassed, state)
		assert.Contains(t, reason, "ended in success")
	})
	t.Run("everything but the scenarios passed", func(t *testing.T) {
		w, _ := scenarioWorld(t, "test", "prod")
		w.answer("S1", "fail")
		w.run(t)
		g := w.recs.rec.PRs[0].GateNow()
		if !assert.NotNil(t, g) {
			return
		}
		for _, c := range g.Checks {
			assert.NotEmpty(t, c.Reason, c.Name)
			if c.Name != model.GateScenarios {
				assert.Equal(t, model.GatePassed, c.State, c.Name)
			}
		}
		for _, name := range []string{model.GatePull, model.GateCI} {
			for _, c := range g.Checks {
				if c.Name == name {
					assert.Contains(t, c.URL, "https://github.com/alice/portal/pull/7", name)
				}
			}
		}
	})
	t.Run("a tier that asks for no scenarios", func(t *testing.T) {
		w, ft := scenarioWorld(t, "prod")
		ft.checks = nil
		w.act.Reviews = &fakeReviews{reaction.Hold{Why: "the review of 1111111 is not done yet"}}
		w.run(t)
		_, reason := w.gate(model.GateScenarios)
		assert.Equal(t, " later: S1", reason)
	})
	for name, tc := range map[string]struct {
		set        func(w *world)
		pull, ci   string
		pullReason string
	}{
		"a draft with a running check": {set: func(w *world) {
			w.gh.repo.pr.Draft = true
			w.gh.repo.checks[0].Status, w.gh.repo.checks[0].Conclusion = "in_progress", ""
		}, pull: model.GateHolds, ci: model.GateWaits, pullReason: "draft"},
		"GitHub computes, a check runs": {set: func(w *world) {
			w.gh.repo.pr.MergeableState = "unknown"
			w.gh.repo.checks[0].Status, w.gh.repo.checks[0].Conclusion = "in_progress", ""
		}, pull: model.GateWaits, ci: model.GateWaits, pullReason: "computing"},
		"a conflict, a neutral check": {set: func(w *world) {
			w.gh.repo.pr.MergeableState = "dirty"
			w.gh.repo.checks[0].Conclusion = "neutral"
		}, pull: model.GateHolds, ci: model.GateHolds},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := scenarioWorld(t)
			tc.set(w)
			w.run(t)
			state, reason := w.gate(model.GatePull)
			assert.Equal(t, tc.pull, state, reason)
			assert.Contains(t, reason, tc.pullReason)
			state, reason = w.gate(model.GateCI)
			assert.Equal(t, tc.ci, state, reason)
		})
	}
}
