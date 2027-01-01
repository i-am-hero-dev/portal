package reaction

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The timer saw shaB after its wait; the plan runs after the pull request changed.
func TestQuiet_APermissionLapses(t *testing.T) {
	for name, since := range map[string]func(w *pushedWorld){
		"the head left and came back": func(w *pushedWorld) { w.head(7, shaC); w.head(7, shaB) },
		"the pull request is closed": func(w *pushedWorld) {
			w.record.PRs[0].State, w.record.Commits = deliverymodel.PRClosed, nil // shaA is not on main
		},
		"another one has the same head, pushed just now": func(w *pushedWorld) {
			other := w.record.PRs[0]
			other.Number, other.HeadAt = 8, w.now()
			w.record.PRs = append(w.record.PRs, other)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := inReview(t)
			w.now = func() time.Time { return noon }
			w.head(7, shaB)
			pr := w.record.PRs[0]
			seen := &Head{Repo: "acme/shop", SHA: shaB, Quiet: true, PR: 7, Changes: pr.HeadChanges}
			w.now = func() time.Time { return noon.Add(Grace) }
			since(w)

			require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice", Head: seen}))

			assert.Empty(t, w.planned(), "nor the commit that was replaced")
			assert.Empty(t, w.launched)
		})
	}
}

// Without a change the permission holds, also for a planner whose clock is behind the timer's.
func TestQuiet_APermissionHolds(t *testing.T) {
	for _, permitted := range []bool{false, true} {
		w, seen := lookedAt(t)
		in := PlanInput{TenantID: "alice", Person: "alice"}
		if permitted {
			in.Head = seen
		}
		w.now = func() time.Time { return noon.Add(time.Minute + Grace - time.Second) }

		require.NoError(t, w.plan(t.Context(), in))

		assert.Equal(t, permitted, slices.Contains(w.planned(), shaB), "permitted %v", permitted)
	}
}

// Merged before the plan, the commit is planned only when a report names it.
func TestQuiet_AMergeEndsThePermission(t *testing.T) {
	for name, reported := range map[string]bool{"not reported": false, "reported": true} {
		t.Run(name, func(t *testing.T) {
			w, seen := lookedAt(t)
			if reported {
				w.report.Report.Commits = append(w.report.Report.Commits, taskmodel.CommitRef{SHA: shaB})
			}
			w.record.PRs[0].State = deliverymodel.PRMerged

			require.NoError(t, w.plan(t.Context(), PlanInput{TenantID: "alice", Person: "alice", Head: seen}))

			assert.Equal(t, reported, slices.Contains(w.planned(), shaB))
		})
	}
}

// A plan that was asked for before the permission named its pull request.
func TestQuiet_APermissionWithoutAPullRequest(t *testing.T) {
	w := inReview(t)
	w.now = func() time.Time { return noon.Add(time.Minute) }
	w.head(7, shaB)
	old := PlanInput{TenantID: "alice", Person: "alice", Head: &Head{Repo: "acme/shop", SHA: shaB, Quiet: true}}
	w.now = func() time.Time { return noon.Add(Grace) }
	require.NoError(t, w.plan(t.Context(), old))
	assert.Empty(t, w.planned())

	w.now = func() time.Time { return noon.Add(time.Minute + Grace) }
	require.NoError(t, w.plan(t.Context(), old))
	assert.Equal(t, []string{shaB}, w.planned())
}
