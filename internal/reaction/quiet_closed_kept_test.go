package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// Who reports a commit of a pull request that is closed already asks for its review. The timer
// is of other work.
func TestClosed_ReportedAfterTheClose(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaD)
	w.commits["acme/shop"] = append(w.commits["acme/shop"], Commit{SHA: shaD, At: noon})
	w.second(deliverymodel.PRClosed, shaD)
	w.record.PRs[1].ClosedAt = noon.Add(-time.Hour) // its last event, a new label, came after the report
	require.NoError(t, w.quietPlan(seen))
	assert.Contains(t, w.planned(), shaB)
	assert.True(t, w.stored[0].names(shaD) || w.stored[len(w.stored)-1].names(shaD), "read with it or by itself")
}

// The commit is under the head of the open pull request too, which only GitHub knows. What was
// never a head is found and read; a head of the closed one is noted as skipped, not asked for.
func TestClosed_ACommitOfOpenWorkStays(t *testing.T) {
	for name, below := range map[string]string{"never a head": shaD, "a head of the closed one": shaB} {
		t.Run(name, func(t *testing.T) {
			w, seen := lookedAt(t)
			w.reports(below)
			w.commits["acme/shop"] = append([]Commit{{SHA: shaD, At: noon.Add(-2 * time.Hour)}}, w.commits["acme/shop"]...)
			w.offMain = true
			w.second(deliverymodel.PROpen, shaC)
			w.close(7)
			require.NoError(t, w.quietPlan(seen))
			require.Equal(t, []string{shaC}, w.planned())
			if below == shaB {
				assert.Equal(t, []Skip{{Repo: "acme/shop", SHA: below, Report: w.report.ID, PRs: []int{7}}}, w.stored[0].Skipped)
				return
			}
			assert.True(t, w.stored[0].names(below))
		})
	}
}

// Anybody can open and close a pull request with the task's branch name from a fork.
func TestClosed_AForkTakesNothing(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaB, shaC)
	w.second(deliverymodel.PRClosed, shaC)
	w.record.PRs[1].Fork = true
	require.NoError(t, w.quietPlan(seen))
	require.NotEmpty(t, w.planned())
	assert.True(t, w.stored[len(w.stored)-1].names(shaC))
}

// Only the plan at the end of a wait leaves work out.
func TestClosed_AHandOverIsPlanned(t *testing.T) {
	w, _ := lookedAt(t)
	w.reports(shaB)
	w.close(7)
	require.NoError(t, w.quietPlan(nil))
	assert.Equal(t, []string{shaB}, w.planned())
}

func TestClosed_OpenedAgain(t *testing.T) {
	w, seen := lookedAt(t)
	w.reports(shaB)
	w.close(7)
	w.record.PRs[0].State = deliverymodel.PROpen
	require.NoError(t, w.quietPlan(seen))
	assert.Equal(t, []string{shaB}, w.planned())
}
