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

func verdictAt(minute int, verdict, sha string) *taskmodel.Comment {
	return &taskmodel.Comment{AuthorID: "t#codex-1", CreatedAt: noon.Add(time.Duration(minute) * time.Minute),
		Review: &taskmodel.Review{Verdict: verdict, SHA: sha}}
}

// besideTask is the gate of a task that has commits A and B, beside another task that has them too.
func besideTask(t *testing.T, record Record, own, there []*taskmodel.Comment, reported ...string) *Gate {
	t.Helper()
	w := &world{every: true, repos: []string{"acme/shop", "acme/app"}, others: []deliverymodel.Delivery{{TaskID: bson.NewObjectID()}}}
	refs := make([]taskmodel.CommitRef, 0, len(reported))
	for _, sha := range reported {
		refs = append(refs, taskmodel.CommitRef{SHA: sha})
	}
	w.report = handOver(refs...)
	w.record = &deliverymodel.Delivery{Commits: []deliverymodel.Commit{{Repo: "acme/shop", SHA: shaA}, {Repo: "acme/app", SHA: shaB}}}
	filed := mocks.NewFiled(t)
	filed.EXPECT().Verdicts(mock.Anything, mock.Anything).Return(there, nil).Maybe()
	return &Gate{Records: listed{record}, Plan: w.planner(), Said: spoken(own), Filed: filed}
}

func TestHoldsClose_ABorrowedOkOfOtherWorkAnswersNoEndedCheck(t *testing.T) {
	gaveUp := rec(shaB, StateFailed)
	gaveUp.Repo = "acme/app" // B and the unrelated commit are in one repo
	ended := noon.Add(70 * time.Minute)
	gaveUp.CreatedAt, gaveUp.UpdatedAt, gaveUp.EndedAt = noon.Add(time.Hour), ended, &ended
	unrelated := strings.Repeat("e5", 20)
	g := besideTask(t, gaveUp, []*taskmodel.Comment{verdictAt(1, taskmodel.ReviewOK, shaA)}, []*taskmodel.Comment{verdictAt(90, taskmodel.ReviewOK, unrelated)}, shaB)
	g.Plan.Deliveries.(*world).record.Commits = append(g.Plan.Deliveries.(*world).record.Commits, deliverymodel.Commit{Repo: "acme/app", SHA: unrelated})

	why, err := g.HoldsClose(t.Context(), demoTask())

	require.NoError(t, err)
	assert.Contains(t, why, shaB[:8])
}

func TestHoldsClose_ABackThereOnAnApprovedCommitHoldsNothingElse(t *testing.T) {
	own := []*taskmodel.Comment{verdictAt(1, taskmodel.ReviewOK, shaA)}
	there := []*taskmodel.Comment{verdictAt(2, taskmodel.ReviewBack, shaA), verdictAt(3, taskmodel.ReviewOK, shaB)}
	g := besideTask(t, rec(shaA, StateOK), own, there, shaA, shaB)

	why, err := g.HoldsClose(t.Context(), demoTask())

	require.NoError(t, err)
	assert.Empty(t, why)
}
