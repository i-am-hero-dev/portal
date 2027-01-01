package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// reports expects one report of WORK-1 and keeps what the service was given.
func (r *rig) reports(got **taskmodel.Report) {
	r.noBack()
	r.comments.CommentService.EXPECT().CreateReport(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *taskmodel.Report) bool {
		*got = in
		return true
	})).Return(&taskmodel.Comment{ID: bson.NewObjectID()}, nil).Once()
}

// noBack is the look for a standing back before a hand-over, which finds none.
func (r *rig) noBack() {
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Once()
}

// handOverArgs is a report_progress that hands WORK-1 over.
func handOverArgs(more map[string]any) map[string]any {
	args := map[string]any{"task_key": "WORK-1", "summary": "done", "state": "ready_for_review"}
	for k, v := range more {
		args[k] = v
	}
	return args
}

// A hand-over with unanswered scenarios stays where it was and says which; update_task
// is refused the same way, and hand_over_anyway reaches the service.
func TestMCP_HandOverWithUnansweredScenarios(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	var got *taskmodel.Report
	r.tasks.HandOvers.EXPECT().HandedOver(mock.Anything, r.work.ID).Return(nil).Once() // the report alone tells it, once
	r.serve()
	moves := func(anyway bool) any {
		return mock.MatchedBy(func(in *task.UpdateInput) bool { return *in.Status == "review" && in.HandOverUnreported == anyway })
	}
	unreported := &task.UnreportedScenariosError{IDs: []string{"S1", "S2"}}

	r.reports(&got)
	r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), moves(false)).Return(nil, unreported).Twice()
	text := r.must("report_progress", handOverArgs(nil))
	assert.Contains(t, text, "2 scenario(s) not reported: S1, S2")
	assert.Contains(t, text, "hand_over_anyway: true")
	assert.Contains(t, text, `"status":"in_progress"`)
	assert.Contains(t, r.refused("update_task", map[string]any{"task_key": "WORK-1", "status": "review"}), "not reported: S1, S2")

	r.updates(r.work, func(in *task.UpdateInput) bool { return in.HandOverUnreported }, func() { r.work.Status = taskmodel.StatusReview })
	assert.Contains(t, r.must("update_task", map[string]any{"task_key": "WORK-1", "status": "review", "hand_over_anyway": true}), `"status":"review"`)
}

// The report keeps who read the work before: "nobody" and "not told" are not the same, nor
// are a cost of 0 and one that is not known.
func TestMCP_ReportPreReads(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusReview
	r.tasks.HandOvers.EXPECT().HandedOver(mock.Anything, r.work.ID).Return(nil)
	var got *taskmodel.Report
	r.serve()
	cost := 1.2
	read := map[string]any{"model": "Fable", "cost_usd": cost, "findings": map[string]any{"blocker": 1, "should": 2, "nit": 0}, "fixed": 3}
	other := map[string]any{"model": "Codex", "findings": map[string]any{"should": 1}, "fixed": 0, "classes": []string{"races"}}

	for name, c := range map[string]struct {
		reads any
		want  []taskmodel.PreRead
	}{
		"not told": {nil, nil},
		"nobody":   {[]any{}, []taskmodel.PreRead{}},
		"read": {[]any{read, other}, []taskmodel.PreRead{
			{Model: "Fable", CostUSD: &cost, Findings: taskmodel.PreReadFindings{Blocker: 1, Should: 2}, Fixed: 3},
			{Model: "Codex", Findings: taskmodel.PreReadFindings{Should: 1}, Classes: []string{"races"}},
		}},
	} {
		r.reports(&got)
		args := handOverArgs(nil)
		if c.reads != nil {
			args["pre_reads"] = c.reads
		}
		r.must("report_progress", args)
		assert.Equal(t, c.want, got.PreReads, name)
	}
	bad := []any{map[string]any{"model": "Fable", "findings": map[string]any{"nit": 1}, "fixed": 2}}
	assert.Contains(t, r.refused("report_progress", handOverArgs(map[string]any{"pre_reads": bad})), "pre_reads 1: fixed must be 0 to the number of findings")
}

// get_task and review_history show the reads of each report as it was stored.
func TestMCP_PreReadsAreShown(t *testing.T) {
	r := newRig(t)
	report := func(reads []taskmodel.PreRead) *taskmodel.Comment {
		return &taskmodel.Comment{
			ID: bson.NewObjectID(), Type: taskmodel.CommentReport,
			Report: &taskmodel.Report{Summary: "s", State: taskmodel.ReportReadyForReview, PreReads: reads},
		}
	}
	all := []*taskmodel.Comment{report(nil), report([]taskmodel.PreRead{}), report([]taskmodel.PreRead{{Model: "Codex", Findings: taskmodel.PreReadFindings{Should: 1}, Classes: []string{"races"}}})}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(all, nil)
	history := taskmocks.NewReviewLog(t)
	history.EXPECT().TaskHistory(mock.Anything, r.work.ID).Return(all, false, nil).Once()
	r.cfg.ReviewLog = history
	r.serve()
	const codex = `"pre_reads":[{"model":"Codex","findings":{"blocker":0,"should":1,"nit":0},"fixed":0,"classes":["races"]}]`

	for tool, args := range map[string]map[string]any{"get_task": {"task_key": "WORK-1", "comments": true}, "review_history": {"task_key": "WORK-1"}} {
		text := r.must(tool, args)
		require.Contains(t, text, codex, tool)
		assert.Contains(t, text, `"pre_reads":[]`, tool)
		assert.Equal(t, 2, strings.Count(text, `"pre_reads":`), "%s: the report that does not tell has no such field", tool)
	}
}
