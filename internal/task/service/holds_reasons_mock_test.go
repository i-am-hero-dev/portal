package service

import (
	"testing"
	"time"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// holdCommentStore and holdTaskStore are the storages with the queries behind holds.
type holdCommentStore struct {
	*mocks.CommentStorage
	*mocks.ReviewVerdicts
	*servicemocks.DecisionReader
}

type holdTaskStore struct {
	*mocks.Storage
	*mocks.WaitReader
	*mocks.HoldReader
}

// heldFacts is what is stored about the one task of a case.
type heldFacts struct {
	verdicts  []*model.Comment
	decisions []*model.Comment
	// live says of a commit whether it is on production; nobody has seen one that is not here.
	live  map[string]bool
	other *model.Task // a task it depends on
}

func holdsOf(t *testing.T, tk *model.Task, f heldFacts) ([]string, string) {
	t.Helper()
	comments := holdCommentStore{mocks.NewCommentStorage(t), mocks.NewReviewVerdicts(t), servicemocks.NewDecisionReader(t)}
	tasks := holdTaskStore{mocks.NewStorage(t), mocks.NewWaitReader(t), mocks.NewHoldReader(t)}
	commits := mocks.NewCommitStates(t)
	for _, c := range append(f.verdicts, f.decisions...) {
		c.TaskID = tk.ID
	}
	comments.ReviewVerdicts.EXPECT().FindReviewVerdicts(mock.Anything, []bson.ObjectID{tk.ID}).Return(f.verdicts, nil).Maybe()
	comments.DecisionReader.EXPECT().FindDecisions(mock.Anything, []bson.ObjectID{tk.ID}).Return(f.decisions, nil).Maybe()
	commits.EXPECT().OpenPulls(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	commits.EXPECT().CommitsLive(mock.Anything, mock.Anything).Return(map[bson.ObjectID]map[string]bool{tk.ID: f.live}, nil).Maybe()
	tasks.WaitReader.EXPECT().FindWaitFields(mock.Anything, mock.Anything, mock.Anything).Return([]*model.Task{tk}, nil).Maybe()
	var others []*model.Task
	if f.other != nil {
		others = append(others, f.other)
	}
	tasks.WaitReader.EXPECT().FindTaskStates(mock.Anything, []string(nil), mock.Anything).Return(others, nil).Maybe()

	s := &CommentServiceImpl{storage: comments, taskStorage: tasks, commits: commits}
	held, err := s.Holds(testCtx(), []*model.Task{tk})
	require.NoError(t, err)
	h := held[tk.ID]
	if h == nil {
		return nil, ""
	}
	var words []string
	for i := range h.Reasons {
		words = append(words, h.Reasons[i].Words())
	}
	wait := ""
	if h.Review != nil {
		wait = h.Review.Text()
	}
	return words, wait
}

// What a task waits for is worked out from its fields, its verdicts, the decisions and
// what is on production.
func TestHolds_WhatATaskWaitsFor(t *testing.T) {
	sha, now := "cccccccccccccccccccccccccccccccccccccccc", utc.Now()
	until := now.Add(time.Hour)
	verdict := func(verdict string, waits *model.HeldReason) []*model.Comment {
		return []*model.Comment{{
			ID: bson.NewObjectID(), Type: model.CommentReview, CreatedAt: now.Add(-time.Minute),
			Review: &model.Review{Verdict: verdict, SHA: sha, WaitsFor: waits},
		}}
	}
	task := func(edit func(*model.Task)) *model.Task {
		tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusTodo}
		edit(tk)
		return tk
	}
	prodCheck := func(tk *model.Task) {
		tk.Status = model.StatusReview
		tk.Scenarios = []model.Scenario{{ID: "S1", Tag: "prod", Text: "@prod\nThen GET https://example.com/\nAnd expect status 200"}}
	}
	sentBack := func(tk *model.Task) {
		tk.Status = model.StatusInProgress
		tk.StatusHistory = []model.StatusChange{{From: model.StatusReview, To: model.StatusInProgress, ChangedAt: now.Add(-time.Minute)}}
	}
	deploy := &model.HeldReason{Kind: model.HeldDeploy, Ref: sha}
	window := &model.HeldReason{Kind: model.HeldWindow, Text: "a day of access log", Until: &until}
	decision := &model.Comment{ID: bson.NewObjectID(), Type: model.CommentDecision, AuthorType: "agent", AuthorID: "tok#7-100-5", Body: "A or B? I recommend A."}
	agreed := &model.Comment{ID: bson.NewObjectID(), Type: model.CommentDecision, AuthorType: "agent", AuthorID: "tok#codex-1", Body: "Agree with A."}
	onDecision := func(tk *model.Task) {
		tk.HeldBy = &model.HeldReason{Kind: model.HeldDecision, Ref: decision.ID.Hex(), Text: "A or B", By: model.ModelClaude}
	}
	other := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2", Status: model.StatusTodo}
	closed := &model.Task{ID: other.ID, Key: "DEMO-2", Status: model.StatusCancelled}
	dependent := task(func(tk *model.Task) { tk.DependsOn = []bson.ObjectID{other.ID} })
	lifted := verdict(model.ReviewBack, window)
	liftedBack := func(tk *model.Task) {
		sentBack(tk)
		tk.HeldPassed = []string{model.HeldWindow + ":" + lifted[0].ID.Hex()}
	}
	liftedDeploy := func(tk *model.Task) {
		prodCheck(tk)
		tk.HeldPassed = []string{model.HeldDeploy + ":" + sha}
	}

	for name, c := range map[string]struct {
		task  *model.Task
		facts heldFacts
		want  []string
		wait  string
	}{
		"a reviewed commit not live yet": {
			task(prodCheck),
			heldFacts{verdicts: verdict(model.ReviewOK, nil), live: map[string]bool{sha: false}},
			[]string{"the deploy of cccccccc"},
			"ok, waits for a production check",
		},
		"the reviewed commit is live": {
			task(prodCheck),
			heldFacts{verdicts: verdict(model.ReviewOK, nil), live: map[string]bool{sha: true}},
			nil, "ok, waits for a production check",
		},
		"a back waits for a deploy": {
			task(sentBack),
			heldFacts{verdicts: verdict(model.ReviewBack, deploy), live: map[string]bool{sha: false}},
			[]string{"the deploy of cccccccc"},
			"",
		},
		"a back waits for a live commit": {task(sentBack), heldFacts{verdicts: verdict(model.ReviewBack, deploy), live: map[string]bool{sha: true}}, nil, ""},
		"a back waits for an unseen one": {task(sentBack), heldFacts{verdicts: verdict(model.ReviewBack, deploy)}, nil, ""},
		"a back waits for a window":      {task(sentBack), heldFacts{verdicts: verdict(model.ReviewBack, window)}, []string{window.Words()}, ""},
		"a later back waits for nothing": {task(sentBack), heldFacts{verdicts: append(verdict(model.ReviewBack, window), verdict(model.ReviewBack, nil)...)}, nil, ""},
		"the window of a back, lifted":   {task(liftedBack), heldFacts{verdicts: lifted}, nil, ""},
		"another back after the lift":    {task(liftedBack), heldFacts{verdicts: verdict(model.ReviewBack, window)}, []string{window.Words()}, ""},
		"the deploy of a check, lifted": {
			task(liftedDeploy),
			heldFacts{verdicts: verdict(model.ReviewOK, nil), live: map[string]bool{sha: false}},
			nil, "ok, waits for a production check",
		},
		"a decision without its answer":  {task(onDecision), heldFacts{decisions: []*model.Comment{decision}}, []string{"A or B, until the decision " + decision.ID.Hex()[:8] + " is answered"}, ""},
		"a decision that has its answer": {task(onDecision), heldFacts{decisions: []*model.Comment{decision, agreed}}, nil, ""},
		"an open question": {
			task(func(tk *model.Task) { tk.Questions = []model.Question{{ID: "Q1"}} }),
			heldFacts{},
			[]string{(&model.HeldReason{Kind: model.HeldQuestion, Ref: "Q1"}).Words()},
			"",
		},
		"an answered decision beside an open question": {
			task(func(tk *model.Task) {
				onDecision(tk)
				tk.Questions = []model.Question{{ID: "Q1", AskedAt: now.Add(-time.Hour)}}
			}),
			heldFacts{decisions: []*model.Comment{decision, agreed}},
			[]string{(&model.HeldReason{Kind: model.HeldQuestion, Ref: "Q1"}).Words()},
			"",
		},
		"a window put by hand":       {task(func(tk *model.Task) { tk.HeldBy = window }), heldFacts{}, []string{window.Words()}, ""},
		"a window put by hand, over": {task(func(tk *model.Task) { tk.HeldBy = &model.HeldReason{Kind: model.HeldWindow, Text: "x", Until: &now} }), heldFacts{}, nil, ""},
		"put by hand on a task now over": {task(func(tk *model.Task) {
			tk.HeldBy = &model.HeldReason{Kind: model.HeldTask, Ref: "DEMO-2", TaskID: other.ID}
		}), heldFacts{other: closed}, nil, ""},
		"a task it depends on":            {dependent, heldFacts{other: other}, []string{"DEMO-2"}, ""},
		"the task it depends on is gone":  {dependent, heldFacts{}, nil, ""},
		"the task it depends on is over":  {dependent, heldFacts{other: closed}, nil, ""},
		"a closed task waits for nothing": {task(func(tk *model.Task) { tk.Status = model.StatusCancelled }), heldFacts{}, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, wait := holdsOf(t, c.task, c.facts)
			assert.Equal(t, c.want, got)
			assert.Equal(t, c.wait, wait)
		})
	}
}
