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
	"iamhero.dev/internal/tasktier"
)

// The task's commit shaB rode in the pull request of its follow-up, cut from its branch.
func TestHoldsClose_TheOkOfTheFollowUpCoversItsPullRequest(t *testing.T) {
	head, merge := strings.Repeat("c3", 20), strings.Repeat("d4", 20)
	said := func(minute int, verdict, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: "t#codex-1", CreatedAt: noon.Add(time.Duration(minute) * time.Minute),
			Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
	}
	ok, back := taskmodel.ReviewOK, taskmodel.ReviewBack
	takesBack := said(3, back, "")
	takesBack.Review.TakesBack = head
	for name, tc := range map[string]struct {
		own, there []*taskmodel.Comment
		holds      bool
	}{
		"reviewed under the follow-up":    {there: []*taskmodel.Comment{said(2, ok, head)}},
		"reviewed nowhere":                {holds: true},
		"an ok on another commit":         {there: []*taskmodel.Comment{said(2, ok, shaA)}, holds: true},
		"sent back there after its ok":    {there: []*taskmodel.Comment{said(2, ok, head), said(3, back, head)}, holds: true},
		"sent back here after that ok":    {own: []*taskmodel.Comment{said(3, back, head)}, there: []*taskmodel.Comment{said(2, ok, head)}, holds: true},
		"the ok there answers the back":   {own: []*taskmodel.Comment{said(2, back, head)}, there: []*taskmodel.Comment{said(3, ok, head)}},
		"sent back there, naming nothing": {there: []*taskmodel.Comment{said(2, ok, head), said(3, back, "")}, holds: true},
		"the ok there taken back":         {there: []*taskmodel.Comment{said(2, ok, head), takesBack}, holds: true},
		"a later back below the head":     {there: []*taskmodel.Comment{said(2, ok, head), said(3, back, shaB)}, holds: true},
	} {
		t.Run(name, func(t *testing.T) {
			follow := bson.NewObjectID()
			w := &world{every: true, repos: []string{"acme/shop"}, others: []deliverymodel.Delivery{{TaskID: follow, PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 2, HeadSHA: head, Commits: []string{shaB, head}}}}}}
			for _, c := range tc.there {
				c.TaskID = follow
			}
			w.report = handOver(taskmodel.CommitRef{SHA: shaB})
			w.record = &deliverymodel.Delivery{PRs: []deliverymodel.PR{
				{Repo: "acme/shop", Number: 1, State: deliverymodel.PRMerged, HeadSHA: shaA, Commits: []string{shaA}},
				{Repo: "acme/shop", Number: 2, State: deliverymodel.PRMerged, HeadSHA: head, MergeSHA: merge, Commits: []string{shaB, head}},
			}}
			filed := mocks.NewFiled(t)
			filed.EXPECT().Verdicts(mock.Anything, mock.Anything).Return(tc.there, nil).Maybe()
			own := append([]*taskmodel.Comment{said(1, ok, shaA)}, tc.own...)
			records := listed{rec(shaA, StateOK)}
			g := &Gate{Records: records, Plan: w.planner(), Said: spoken(own), Filed: filed}

			why, err := g.HoldsClose(t.Context(), demoTask())

			require.NoError(t, err)
			if !tc.holds {
				assert.Empty(t, why)
				return
			}
			assert.Contains(t, why, "it needs a "+tasktier.ReviewCheck+" review, and commit "+shaB[:8])
		})
	}
}

// Only the follow-up's record has the pull request, and a check of the commit ended with no verdict.
func TestHoldsClose_OnlyTheFollowUpHasThePullRequest(t *testing.T) {
	head := strings.Repeat("c3", 20)
	at := func(minute int, sha string) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: "t#codex-1", CreatedAt: noon.Add(time.Duration(minute) * time.Minute),
			Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: sha}}
	}
	w := &world{every: true, repos: []string{"acme/shop"}, others: []deliverymodel.Delivery{{TaskID: bson.NewObjectID(), PRs: []deliverymodel.PR{
		{Repo: "acme/shop", Number: 2, State: deliverymodel.PRMerged, HeadSHA: head, Commits: []string{shaB, head}},
	}}}}
	w.report = handOver(taskmodel.CommitRef{SHA: shaB})
	w.record = &deliverymodel.Delivery{}
	filed := mocks.NewFiled(t)
	filed.EXPECT().Verdicts(mock.Anything, mock.Anything).Return([]*taskmodel.Comment{at(90, head)}, nil)
	gaveUp := rec(shaB, StateFailed)
	ended := noon.Add(70 * time.Minute)
	gaveUp.CreatedAt, gaveUp.UpdatedAt, gaveUp.EndedAt = noon.Add(time.Hour), ended, &ended
	g := &Gate{Records: listed{gaveUp}, Plan: w.planner(), Said: spoken([]*taskmodel.Comment{at(1, shaA)}), Filed: filed}

	why, err := g.HoldsClose(t.Context(), demoTask())

	require.NoError(t, err)
	assert.Empty(t, why)
}
