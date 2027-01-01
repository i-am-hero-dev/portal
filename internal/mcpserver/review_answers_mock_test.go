package mcpserver_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

const rvEvidence = "git log main: 41 commits in the week, the table says 41"

// rvManual makes WORK-1 a task with one @manual scenario, and answers passes it.
func rvManual(v *rvRig) {
	v.work.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual", Text: "the table matches git"}}
}

func rvAnswer(id string, passed bool) []map[string]any {
	return []map[string]any{{"id": id, "passed": passed, "evidence": rvEvidence}}
}

// The answers of an ok that counts are stored with the verdict and then put on the task
// for the commit that was read; when that is not done, the reviewer hears why.
func TestReviewAnswers_OfAnOKThatCounts(t *testing.T) {
	for name, c := range map[string]struct {
		passed bool
		kept   bool
		err    error
		note   string
	}{
		"passed":                        {passed: true, kept: true},
		"failed":                        {kept: true},
		"newer work replaced them":      {passed: true, note: "newer work or a newer report replaced them"},
		"they could not be stored then": {passed: true, err: errors.New("down"), note: "storing them on the task failed"},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			rvManual(v)
			id := v.held(rvSHA)
			stored := v.stores()
			v.answered(id, rvSHA)
			v.comments.ReviewAnswerKeeper.EXPECT().KeepReviewAnswers(mock.Anything, v.work.ID, mock.Anything, rvSHA).Return(c.kept, c.err).Once()
			args := v.verdict(id, "ok")
			args["scenario_answers"] = rvAnswer("S1", c.passed)
			text := v.serve().must("review_task", args)
			if c.note == "" {
				assert.NotContains(t, text, "scenario_answers")
			} else {
				assert.Contains(t, text, c.note)
			}
			require.Len(t, stored.review.Answers, 1)
			got := stored.review.Answers[0]
			assert.Equal(t, []string{"S1", rvEvidence, "work agent"}, []string{got.ID, got.Evidence, got.By})
			assert.Equal(t, map[bool]string{true: "pass", false: "fail"}[c.passed], got.Result)
		})
	}
}

// Only an ok that counts writes on the task: a back, a verdict of a replaced review and
// an ok without a commit keep the answers in the review.
func TestReviewAnswers_ThatDoNotCount(t *testing.T) {
	for name, c := range map[string]struct {
		verdict, sha, note string
		replaced           bool
	}{
		"a back":            {verdict: "back", sha: rvSHA, note: "an ok that counts puts them on the task"},
		"a replaced review": {verdict: "ok", sha: rvSHA, replaced: true, note: "the task was not changed"},
		"no commit":         {verdict: "ok", note: "this review names no commit"},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			rvManual(v)
			id := ""
			if c.sha != "" {
				id = v.held(c.sha)
			}
			v.stores()
			switch {
			case c.replaced:
				v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
			case id != "":
				v.answered(id, c.sha)
			}
			if c.verdict == "back" {
				v.sentBack()
			}
			args := v.verdict(id, c.verdict)
			args["scenario_answers"] = rvAnswer("S1", true)
			assert.Contains(t, v.serve().must("review_task", args), c.note)
		})
	}
}

// A refused answer stores no verdict: the reviewer posts it again.
func TestReviewAnswers_RefusedStoresNothing(t *testing.T) {
	v := newRVRig(t)
	rvManual(v)
	args := v.verdict("", "ok")
	args["scenario_answers"] = rvAnswer("S9", true)
	assert.Contains(t, v.serve().refused("review_task", args), "Nothing was stored")
}

// A session that was asked for the review answers the same way, for the commit of its
// record.
func TestReviewAnswers_OfAnAskedReview(t *testing.T) {
	v := newRVRig(t)
	rvManual(v)
	rec, id := v.rvRecord("both")
	v.asCodex()
	v.settles(v.asked(rec), rec, "ok", nil)
	v.stores()
	v.leaves(rec, false)
	v.comments.ReviewAnswerKeeper.EXPECT().KeepReviewAnswers(mock.Anything, v.work.ID, mock.Anything, rvSHA).Return(true, nil).Once()
	args := v.verdict(id, "ok")
	args["session_id"], args["scenario_answers"] = rvCodex, rvAnswer("S1", true)
	assert.NotContains(t, v.serve().must("review_task", args), "scenario_answers")
}
