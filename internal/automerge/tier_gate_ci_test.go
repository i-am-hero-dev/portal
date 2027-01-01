package automerge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

// A tier that holds nothing leaves the way of an ok as it is: the label, then the build.
func TestTierGate_NoHoldStartsTheChecksAndWaitsForTheBuild(t *testing.T) {
	w := labelWorld(t)
	w.act.Tiers = &fakeTiers{on: true, verdict: func(tasktier.Diff) string { return "" }}
	assert.Equal(t, ActionWait, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Empty(t, w.gh.repo.merges)

	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
	assert.Equal(t, ActionMerge, w.run(t).Action)
}
