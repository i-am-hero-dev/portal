package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/delivery/model"
)

// The check that a label starts takes minutes to get a machine. All that time the stored look
// names it, and nothing is merged.
func TestGateCard_TheCheckOfTheLabelIsNamed(t *testing.T) {
	w := labelWorld(t)
	w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, State: model.PROpen, HeadSHA: sha1, Branch: "hero/HERO-9"}}
	w.gh.repo.pr.MergeableState = "blocked" // GitHub wants the check too
	w.run(t)
	_, reason := w.gate(model.GateCI)
	assert.Equal(t, "iamhero asks for check build now", reason)
	w.run(t)
	state, reason := w.gate(model.GateCI)
	assert.Equal(t, model.GateWaits, state)
	assert.Contains(t, reason, "iamhero asks for check build since ")

	build := ciCheck("build", "")
	build.Status = "queued"
	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(build))
	w.run(t)
	state, reason = w.gate(model.GateCI)
	assert.Equal(t, model.GateWaits, state)
	assert.Equal(t, "still running or waiting for a machine: build", reason)
	state, reason = w.gate(model.GatePull)
	assert.Equal(t, model.GateUnseen, state, "it is no fault of the pull request")
	assert.Contains(t, reason, "GitHub says blocked")
	assert.Empty(t, w.gh.repo.merges)

	w.push(sha2) // the ask was for the commit before
	w.recs.rec.PRs[0].HeadSHA = sha2
	w.gh.repo.checks = []Check{ciCheck("verify-commits", "success")}
	w.run(t)
	_, reason = w.gate(model.GateCI)
	assert.Equal(t, "iamhero asks for check build now", reason)
}

func TestStillRun(t *testing.T) {
	assert.Equal(t, "still running or waiting for a machine: a, b", stillRun([]string{"b", "a", "b"}))
	assert.Equal(t, "still running or waiting for a machine: a, b, c", stillRun([]string{"c", "b", "a"}))
	assert.Equal(t, "still running or waiting for a machine: a, b, c and 1 more", stillRun([]string{"d", "c", "b", "a"}))
}
