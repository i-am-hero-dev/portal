package reaction

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A check that nobody gave is answered by the task's own verdicts only as its merged
// lines say: an ok on each head, and no later back on the work.
func TestHoldsClose_MergedEndsOfTheTasksOwnVerdicts(t *testing.T) {
	h1, h2 := strings.Repeat("c", 40), strings.Repeat("d", 40)
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 3, m, 0, 0, time.UTC) }
	said := func(m int, verdict, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{CreatedAt: at(m), AuthorID: "t#s1", Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
	}
	named := &taskmodel.Comment{CreatedAt: at(5), Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: shaA}, {SHA: h1}, {SHA: h2}}}}
	merged := func(number int, head string) deliverymodel.PR {
		return deliverymodel.PR{Repo: "acme/shop", Number: number, State: deliverymodel.PRMerged, HeadSHA: head, Commits: []string{shaA, head}}
	}
	record := &deliverymodel.Delivery{PRs: []deliverymodel.PR{merged(1, h1), merged(2, h2)}}
	const ok, back = taskmodel.ReviewOK, taskmodel.ReviewBack
	for name, tc := range map[string]struct {
		said  spoken
		holds bool
	}{
		"ok on the commit alone":         {said: spoken{named, said(40, ok, shaA)}, holds: true},
		"ok on one head":                 {said: spoken{named, said(40, ok, h1)}, holds: true},
		"ok on both heads":               {said: spoken{named, said(40, ok, h1), said(41, ok, h2)}},
		"a back on the commit after one": {said: spoken{named, said(40, ok, h1), said(41, ok, h2), said(42, back, shaA), said(43, ok, h1)}, holds: true},
	} {
		t.Run(name, func(t *testing.T) {
			r, ended := rec(shaA, StateFailed), at(30)
			r.CreatedAt, r.EndedAt = at(10), &ended
			g, _ := gateOf(&world{record: record, noted: taskmodel.ReportedCommits(tc.said)}, r)
			g.Said = tc.said
			why, err := g.HoldsClose(t.Context(), demoTask())
			require.NoError(t, err)
			assert.Equal(t, tc.holds, why != "", why)
		})
	}
}

// The task's own ok of one head stays when the ok of the other is borrowed with a back on it.
func TestHoldsClose_AnOwnHeadSurvivesBorrowing(t *testing.T) {
	h1, h2 := strings.Repeat("c", 40), strings.Repeat("d", 40)
	at := func(m int) time.Time { return noon.Add(time.Duration(m) * time.Minute) }
	said := func(m int, verdict, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{CreatedAt: at(m), AuthorID: "t#s1", Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
	}
	merged := func(number int, head string) deliverymodel.PR {
		return deliverymodel.PR{Repo: "acme/shop", Number: number, State: deliverymodel.PRMerged, HeadSHA: head, Commits: []string{shaB, head}}
	}
	prs := []deliverymodel.PR{merged(1, h1), merged(2, h2)}
	other := bson.NewObjectID()
	there := []*taskmodel.Comment{said(50, taskmodel.ReviewBack, h1), said(51, taskmodel.ReviewOK, h2)}
	for _, c := range there {
		c.TaskID = other
	}
	w := &world{every: true, repos: []string{"acme/shop"}, others: []deliverymodel.Delivery{{TaskID: other, PRs: prs}}}
	w.report = handOver(taskmodel.CommitRef{SHA: shaB})
	w.record = &deliverymodel.Delivery{PRs: prs}
	filed := mocks.NewFiled(t)
	filed.EXPECT().Verdicts(mock.Anything, mock.Anything).Return(there, nil).Maybe()
	gaveUp := rec(shaB, StateFailed)
	ended := at(30)
	gaveUp.CreatedAt, gaveUp.UpdatedAt, gaveUp.EndedAt = at(10), ended, &ended
	g := &Gate{Records: listed{gaveUp}, Plan: w.planner(), Said: spoken([]*taskmodel.Comment{said(40, taskmodel.ReviewOK, h1)}), Filed: filed}

	why, err := g.HoldsClose(t.Context(), demoTask())

	require.NoError(t, err)
	assert.Empty(t, why)
}
