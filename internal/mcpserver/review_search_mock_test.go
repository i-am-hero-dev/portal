package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const (
	rvCode     = "a1b2c3d4"
	rvSearched = "Passes: 1: 1 new, $0.45; 2: 0 new, $0.08"
)

// searches serves a hosted session that reviews rvSHA and whose runner gave rvCode, and
// makes the calls its own. It returns the arguments of a verdict that nothing is wrong with.
func (v *rvRig) searches() func(verdict string) map[string]any {
	id, run := v.held(rvSHA), bson.NewObjectID()
	v.work.ReviewHold.SessionID = runnermodel.CommitReviewer(run)
	h := mocks.NewHostedReviews(v.t)
	h.EXPECT().VerdictCode(mock.Anything, run).Return(rvCode, nil)
	h.EXPECT().ChangedFiles(mock.Anything, run).Return(nil, nil).Maybe()
	h.EXPECT().ByCodex(mock.Anything, mock.Anything).Return(false, nil).Maybe()
	v.rvByRun(&apitokenmodel.Token{RunID: run.Hex(), RunRole: apitokenmodel.RoleReviewer, TaskID: v.work.ID.Hex(), TaskKey: "WORK-1", ProjectID: v.project.ID.Hex(), ReviewKeys: []string{"WORK-1"}, ReviewID: id})
	v.serve(func(s *mcpserver.Server) { s.WithHostedReviews(h) })
	return func(verdict string) map[string]any {
		args := v.verdict(id, verdict)
		args["sha"], args["verdict_code"], args["checked"] = rvSHA, rvCode, []string{"a.go", rvSearched}
		return args
	}
}

// The runner asks for the verdict when its search is over, and says the code then.
func TestReviewTask_NotBeforeTheSearchIsOver(t *testing.T) {
	v := newRVRig(t)
	args := v.searches()("ok")
	for _, code := range []string{"", "wrong", rvCode[:7], rvCode + "0"} {
		args["verdict_code"] = code
		assert.Contains(t, v.refused("review_task", args), "you were not asked for the verdict yet")
	}
	args["verdict_code"], args["checked"] = rvCode, []string{"a.go"}
	assert.Contains(t, v.refused("review_task", args), "copy it from the message that asked for the verdict")

	args["checked"] = []string{"a.go", rvSearched}
	v.stores()
	v.answered(v.work.ReviewHold.ID.Hex(), rvSHA)
	v.must("review_task", args)
}

func TestReviewTask_AHostedFindingNamesItsTest(t *testing.T) {
	v := newRVRig(t)
	v.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: rvScenario("a late event"), Tag: "test"}}
	verdict := v.searches()
	for want, c := range map[string]struct {
		list, severity string
		more           map[string]any
	}{
		"point 1 is a should without its test":     {"points", "should", nil},
		"point 1 is a blocker without its test":    {"points", " blocker ", map[string]any{"scenario": " "}},
		"follow_up 1 is a should without its test": {"follow_ups", "should", nil},
		`has no scenario "S9"`:                     {"points", "should", map[string]any{"scenario_id": "S9"}},
		"longer than 500 characters":               {"points", "should", map[string]any{"no_test": strings.Repeat("a", 501)}},
	} {
		args := verdict("back")
		args["points"] = rvFinding("nit", "a word")
		args[c.list] = []map[string]any{rvTested(c.severity, "it breaks", c.more)}
		assert.Contains(t, v.refused("review_task", args), want)
	}

	stored := v.stores()
	v.answered(v.work.ReviewHold.ID.Hex(), rvSHA)
	v.sentBack()
	args := verdict("back")
	args["points"] = []map[string]any{
		rvTested("blocker", "it merges", map[string]any{"scenario_id": "S1"}),
		rvTested("should", "the text is hard to read", map[string]any{"no_test": "a matter of words"}),
		rvTested("should", "still open", map[string]any{"unfixed": true}),
		rvTested("nit", "a word", nil),
	}
	v.must("review_task", args) // no scenario is added
	assert.Equal(t, "S1", stored.review.Points[0].ScenarioID)
	assert.Equal(t, "a matter of words", stored.review.Points[1].NoTest)
}
