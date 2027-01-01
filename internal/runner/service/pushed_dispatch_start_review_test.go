package service

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/mcpserver"
	projectmocks "iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/reaction"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// places is the service that gives the one place of a reviewer in production, for the
// automatic review and for start_review.
func (w *dispatchWorld) places() *tasksvc.HandoffService {
	// SetReviewSHA comes from the comment storage mock, the verdicts from their own.
	verdicts := struct {
		*taskmocks.ReviewVerdicts
		*taskmocks.CommentStorage
	}{taskmocks.NewReviewVerdicts(w.t), taskmocks.NewCommentStorage(w.t)}
	verdicts.CommentStorage.EXPECT().SetReviewSHA(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	verdicts.ReviewVerdicts.EXPECT().FindReviewVerdicts(mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, ids []bson.ObjectID) ([]*taskmodel.Comment, error) {
			said, err := w.verdictComments(ctx, ids)
			if f := w.between; f != nil {
				w.between = nil
				f()
			}
			return said, err
		}).Maybe()
	return tasksvc.NewHandoffService(w.placeStorage(), verdicts, event.NewNoopPublisher(zap.NewNop()), nil, zap.NewNop())
}

// placeStorage stores the place under the conditions of the database: it is free, and no
// verdict came since the task was read.
func (w *dispatchWorld) placeStorage() *taskmocks.HandoffStorage {
	m := taskmocks.NewHandoffStorage(w.t)
	e := m.EXPECT()
	e.FindByID(mock.Anything, w.task.ID).RunAndReturn(w.readTask).Maybe()
	e.SetReviewHold(mock.Anything, w.task.ID, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, r *taskmodel.ReviewHold, seen *taskmodel.VerdictCommit, now time.Time) (bool, error) {
			if w.task.ReviewHold.ActiveAt(now) || w.task.VerdictCommit != seen {
				return false, nil
			}
			w.task.ReviewHold = r
			w.task.StartedReviews = append(w.task.StartedReviews, taskmodel.StartedReview{ID: r.ID, SHA: r.SHA})
			return true, nil
		}).Maybe()
	e.ClearReviewHold(mock.Anything, w.task.ID, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _, id bson.ObjectID, by *taskmodel.VerdictCommit) (bool, error) {
			if h := w.task.ReviewHold; h == nil || h.ID != id {
				return false, nil
			}
			w.task.ReviewHold = nil
			if by != nil {
				w.task.VerdictCommit = by
			}
			return true, nil
		}).Maybe()
	return m
}

// startReview calls the tool as the orchestrator does; it returns the answer.
func (w *dispatchWorld) startReview() string {
	w.t.Helper()
	byKey := taskmocks.NewService(w.t)
	byKey.EXPECT().GetByKey(mock.Anything, "DEMO-1").RunAndReturn(func(ctx context.Context, _ string) (*taskmodel.Task, error) {
		return w.readTask(ctx, w.task.ID)
	}).Maybe()
	srv, err := mcpserver.New(&mcpserver.Config{Tasks: byKey, Comments: taskmocks.NewCommentService(w.t), Projects: projectmocks.NewService(w.t), Handoffs: w.places(), Logger: zap.NewNop()})
	require.NoError(w.t, err)
	srv.WithHostedReviews(w.hosted())
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tokenhandlers.WithToken(tenant.Set(c.Context(), "alice"), &apitokenmodel.Token{Scopes: []string{apitokenmodel.ScopeTasksDispatch}}))
		return c.Next()
	})
	srv.RegisterRoutes(app)
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"start_review","arguments":{"task_key":"DEMO-1","sha":"`+fixSHA+`","reviewer":"Codex"}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: time.Minute})
	require.NoError(w.t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(w.t, err)
	require.NoError(w.t, resp.Body.Close())
	return string(body)
}

const (
	itStarts = "a hosted Codex session reviews it"
	goesOn   = "reads b2b2b2b2 since"
)

// answer is what start_review says when it is free to start, or else.
func (w *dispatchWorld) answer(free string) string {
	if w.author == reaction.CodexModel {
		return ErrCodexWork.Error() // the tool starts only Codex, which did the work
	}
	return free
}

// start_review and the automatic review of one commit, in each order: one hosted run
// is started, counted over both.
func TestDispatch_BesideStartReview(t *testing.T) {
	for name, play := range map[string]func(w *dispatchWorld, pr int){
		"start_review comes after it": func(w *dispatchWorld, pr int) {
			w.push(pr, nil)
			assert.Contains(w.t, w.startReview(), w.answer(goesOn))
			w.oneHosted()
		},
		"start_review comes within the grace": func(w *dispatchWorld, pr int) {
			at := map[time.Duration]func(){time.Minute: func() { assert.Contains(w.t, w.startReview(), w.answer(itStarts)) }}
			if w.author != reaction.CodexModel { // it gives its verdict before the next look
				at[4*time.Minute] = func() {
					w.oneStart()
					w.accept()
				}
			}
			w.push(pr, at)
			if w.author == reaction.CodexModel {
				w.oneHosted()
				return
			}
			assert.Len(w.t, w.runs, 1, "it was read already")
			assert.Empty(w.t, w.stored)
		},
		// Both have seen a free place. The one that was asked in between takes it.
		"start_review takes the place while the automatic one is taking it": func(w *dispatchWorld, pr int) {
			w.between = func() { assert.Contains(w.t, w.startReview(), w.answer(itStarts)) }
			w.push(pr, nil)
			assert.Nil(w.t, w.between)
			if w.author == reaction.CodexModel {
				w.oneHosted()
				return
			}
			r := w.oneStart()
			require.Len(w.t, w.stored, 1)
			assert.NotEqual(w.t, r.CommitReview.ReviewID, w.stored[0].Last().RunID)
			ctx := tenant.Set(w.t.Context(), "alice")
			s, err := w.dispatch(ctx, w.stored[0])
			require.NoError(w.t, err)
			assert.Equal(w.t, reaction.Later, s.Outcome, "it waits for the verdict of the other")
			w.accept()
			s, err = w.dispatch(ctx, w.stored[0])
			require.NoError(w.t, err)
			assert.Equal(w.t, reaction.Over, s.Outcome)
			assert.True(w.t, w.stored[0].Taken, "and has it now")
			assert.Len(w.t, w.runs, 1)
		},
		"the automatic one takes the place while start_review is taking it": func(w *dispatchWorld, pr int) {
			w.between = func() { w.push(pr, nil) }
			said := w.startReview()
			assert.Contains(w.t, said, w.answer(goesOn))
			if w.author == reaction.CodexModel { // refused before it looked at the place
				require.NotNil(w.t, w.between)
				w.between = nil
				w.push(pr, nil)
			}
			assert.Nil(w.t, w.between)
			w.oneHosted()
		},
	} {
		t.Run(name, func(t *testing.T) { eachWay(t, func(_ *testing.T, w *dispatchWorld, pr int) { play(w, pr) }) })
	}
}

// accept is the ok of the review in progress.
func (w *dispatchWorld) accept() {
	w.said = append(w.said, &taskmodel.Comment{AuthorID: "tok#" + w.task.ReviewHold.SessionID, CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: fixSHA}})
	w.task.ReviewHold = nil
}
