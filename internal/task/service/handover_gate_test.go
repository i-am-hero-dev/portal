package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// needsPull refuses every move to review.
type needsPull struct{}

func (needsPull) CheckMoveToReview(_ context.Context, _ *taskmodel.Task, page bool) error {
	if page {
		return errx.Validation("a page: use report_progress")
	}
	return errx.Validation("hand it over with report_progress")
}

func TestHandOverGate_OnlyAnAgentPastItsReportIsRefused(t *testing.T) {
	system := actor.Set(testCtx(), actor.Actor{ID: "auto-merge", Type: actor.TypeSystem})
	review, done, title := taskmodel.StatusReview, taskmodel.StatusDone, "count the rows"
	for name, tc := range map[string]struct {
		ctx     context.Context
		from    string
		input   task.UpdateInput
		noGate  bool
		refused bool
		says    string
	}{
		"an agent":                          {ctx: agentCtx(), input: task.UpdateInput{Status: &review}, refused: true},
		"an agent that says anyway":         {ctx: agentCtx(), input: task.UpdateInput{Status: &review, HandOverUnreported: true}, refused: true},
		"an agent past the workflow":        {ctx: agentCtx(), input: task.UpdateInput{Status: &review, Checkoff: true}, refused: true},
		"its report":                        {ctx: agentCtx(), input: task.UpdateInput{Status: &review, HandOverChecked: true}},
		"an ok that undoes a back":          {ctx: agentCtx(), input: task.UpdateInput{Status: &review, RestoresReview: true}},
		"a direct close on its way":         {ctx: agentCtx(), input: task.UpdateInput{Status: &review, Auto: true}},
		"an agent edits a task in review":   {ctx: agentCtx(), from: review, input: task.UpdateInput{Title: &title}},
		"an agent closes it":                {ctx: agentCtx(), from: review, input: task.UpdateInput{Status: &done}},
		"an agent opens a done task again":  {ctx: agentCtx(), from: done, input: task.UpdateInput{Status: &review, Checkoff: true}, refused: true},
		"an agent on a page":                {ctx: agentCtx(), input: task.UpdateInput{Status: &review, FromPage: true}, refused: true, says: "a page"},
		"a person":                          {ctx: testCtx(), input: task.UpdateInput{Status: &review}},
		"the system":                        {ctx: system, input: task.UpdateInput{Status: &review}},
		"an agent where nobody asks for it": {ctx: agentCtx(), input: task.UpdateInput{Status: &review}, noGate: true},
	} {
		t.Run(name, func(t *testing.T) {
			oid, projectOID, updates := bson.NewObjectID(), bson.NewObjectID(), 0
			from := tc.from
			if from == "" {
				from = taskmodel.StatusInProgress
			}
			svc, _ := newTestService(t, &mockStorage{
				findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
					return &taskmodel.Task{ID: oid, Title: "rows", Status: from, ProjectID: projectOID}, nil
				},
				updateFn: func(context.Context, *taskmodel.Task) error { updates++; return nil },
			}, gateProject(projectOID))
			if !tc.noGate {
				svc.SetHandOverGate(needsPull{})
			}
			_, err := svc.Update(tc.ctx, oid.Hex(), &tc.input)
			if tc.refused {
				require.ErrorContains(t, err, "report_progress")
				require.ErrorContains(t, err, tc.says)
				assert.Zero(t, updates, "nothing is stored")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 1, updates)
		})
	}
}

// refusesBack is a HandBackGate with a back that stands.
type refusesBack struct{}

func (refusesBack) CheckHandBack(context.Context, *taskmodel.Task, *taskmodel.Report) error {
	return errx.Validation("the back of aaaaaaa1 is not fixed: push the fix first")
}

func TestHandBackGate_AMoveToReviewIsRefused(t *testing.T) {
	oid, projectOID, updates := bson.NewObjectID(), bson.NewObjectID(), 0
	svc, _ := newTestService(t, &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: oid, Title: "rows", Status: taskmodel.StatusInProgress, ProjectID: projectOID}, nil
		},
		updateFn: func(context.Context, *taskmodel.Task) error { updates++; return nil },
	}, gateProject(projectOID))
	svc.SetHandBackGate(refusesBack{})
	review := taskmodel.StatusReview
	_, err := svc.Update(agentCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.ErrorContains(t, err, "push the fix first")
	_, err = svc.Update(agentCtx(), oid.Hex(), &task.UpdateInput{Status: &review, HandOverChecked: true, NoCommits: true})
	require.ErrorContains(t, err, "push the fix first", "a run that made no commit")
	assert.Zero(t, updates)
	_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &review})
	require.ErrorContains(t, err, "the back of aaaaaaa1", "the owner too")
	assert.Zero(t, updates)
}
