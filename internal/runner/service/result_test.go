package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestNoResult(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	report := func(by, state string, after time.Duration) *taskmodel.Comment {
		return &taskmodel.Comment{AuthorID: by, CreatedAt: start.Add(after), Report: &taskmodel.Report{State: state}}
	}
	asked := func(after time.Duration, answer, ref string) []taskmodel.Question {
		return []taskmodel.Question{{ID: "Q1", AskedAt: start.Add(after), Answer: answer, Ref: ref}}
	}
	moot := asked(time.Minute, "Task cancelled: duplicate", "")
	moot[0].AnsweredWith = taskmodel.AnswerMoot
	done := []*taskmodel.Comment{report("own", taskmodel.ReportWorking, time.Minute)}
	for name, c := range map[string]struct {
		comments  []*taskmodel.Comment
		questions []taskmodel.Question
		want      string
	}{
		"reported":                          {done, nil, ""},
		"said nothing":                      {nil, nil, nothingReported},
		"a comment is not a report":         {[]*taskmodel.Comment{{AuthorID: "own"}}, nil, nothingReported},
		"the report of another run":         {[]*taskmodel.Comment{report("other", taskmodel.ReportWorking, time.Minute)}, nil, nothingReported},
		"blocked":                           {append([]*taskmodel.Comment{report("own", taskmodel.ReportBlocked, time.Hour)}, done...), nil, reportedBlocked},
		"went on after it was blocked":      {append([]*taskmodel.Comment{report("own", taskmodel.ReportBlocked, time.Second)}, done...), nil, ""},
		"waits for the owner":               {done, asked(time.Minute, "", ""), askedTheOwner},
		"the owner answered":                {done, asked(time.Minute, "yes", ""), ""},
		"a cancel closed the question":      {done, moot, askedTheOwner},
		"a question from before the run":    {done, asked(-time.Minute, "", ""), ""},
		"the offer to split is no question": {done, asked(time.Minute, "", taskmodel.SplitRefPrefix+"1"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			tokens := struct {
				*svcmocks.RunTokens
				*svcmocks.RunTokenLister
			}{svcmocks.NewRunTokens(t), svcmocks.NewRunTokenLister(t)}
			tokens.RunTokenLister.EXPECT().RunTokenIDs(mock.Anything, "alice", mock.Anything).Return([]string{"own"}, nil)
			reports := svcmocks.NewReports(t)
			reports.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(c.comments, nil).Maybe()
			s := &Runs{cfg: RunConfig{Tasks: givenTasks(t, &taskmodel.Task{Questions: c.questions})}, tokens: tokens, reports: reports}
			why, err := s.noResult(t.Context(), &model.Run{ID: bson.NewObjectID(), TenantID: "alice", CreatedAt: start})
			require.NoError(t, err)
			require.Equal(t, c.want, why)
			_, err = s.noResult(t.Context(), &model.Run{Orchestration: model.Orchestration{Orchestrator: &model.OrchestratorJob{}}})
			require.Error(t, err)
		})
	}
}
