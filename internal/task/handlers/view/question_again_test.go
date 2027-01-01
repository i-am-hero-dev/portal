package view

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// fillClosed makes tk a task with a closed question about a merge.
func fillClosed(tk *model.Task) {
	at := utc.Now()
	*tk = model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusReview, Questions: []model.Question{{
		ID: "Q1", Text: "Merge it?", Kind: model.KindAccess, MergePR: &model.PullRef{Repo: "acme/shop", Number: 4},
		RecordedBy: "codex", AnsweredWith: model.AnswerMoot, AnsweredAt: &at,
	}}}
}

func againHandler(t *testing.T, tk *model.Task, openReads int) *QuestionHandler {
	t.Helper()
	fillClosed(tk)
	return NewQuestionHandler(mocks.NewService(t), mocks.NewQuestionDesk(t), mocks.NewCommentService(t), nil, zap.NewNop()).WithDeliveries(&mergedPulls{openReads: openReads})
}

// mergedPulls says that acme/shop#4 is open for the first reads and merged after them.
type mergedPulls struct{ openReads int }

func (m *mergedPulls) Get(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
	state := deliverymodel.PRMerged
	if m.openReads > 0 {
		m.openReads, state = m.openReads-1, deliverymodel.PROpen
	}
	return &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 4, State: state}}}, nil
}

// againDesk is the desk of a task with a closed question about a merge.
type againDesk struct {
	*mocks.QuestionDesk
	ended []task.MergedPull
}

func (d *againDesk) EndMergeQuestions(_ context.Context, _ bson.ObjectID, merged []task.MergedPull) error {
	d.ended = merged
	return nil
}

func againRig(t *testing.T, openReads int) (*againDesk, *model.Task, func() (int, string)) {
	t.Helper()
	tk := &model.Task{}
	fillClosed(tk)
	desk := &againDesk{QuestionDesk: mocks.NewQuestionDesk(t)}
	h := NewQuestionHandler(oneTask(t, tk), desk, mocks.NewCommentService(t), nil, zap.NewNop()).WithDeliveries(&mergedPulls{openReads: openReads})
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h.RegisterRoutes(app)
	return desk, tk, func() (int, string) {
		res, err := app.Test(httptest.NewRequest(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/questions/Q1/again", nil), dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		return res.StatusCode, string(body)
	}
}

func TestAskAgain_MergedPullRequestIsRefused(t *testing.T) {
	_, _, post := againRig(t, 0)
	code, body := post()
	assert.Equal(t, http.StatusConflict, code)
	assert.Contains(t, body, "the pull request is merged")
}

func TestAskAgain_MergedMeanwhile(t *testing.T) {
	desk, tk, post := againRig(t, 1)
	desk.EXPECT().AskAgain(mock.Anything, tk.ID.Hex(), "Q1").Return(tk, nil).Once()
	code, _ := post()
	assert.Equal(t, http.StatusOK, code)
	require.Len(t, desk.ended, 1)
	assert.Equal(t, 4, desk.ended[0].Number)
}

func TestQuestions_AskMeAgainOnlyWhereItWorks(t *testing.T) {
	for name, c := range map[string]struct {
		openReads int
		change    func(*model.Task)
		shown     bool
	}{
		"closed by two models": {1, func(*model.Task) {}, true},
		"merged":               {0, func(*model.Task) {}, false},
		"closed by iamhero":    {1, func(tk *model.Task) { tk.Questions[0].RecordedBy = "" }, false},
		"done":                 {1, func(tk *model.Task) { tk.Status = model.StatusDone }, false},
		"cancelled":            {1, func(tk *model.Task) { tk.Status = model.StatusCancelled }, false},
		"asked again": {1, func(tk *model.Task) {
			tk.Questions = append(tk.Questions, model.Question{ID: "Q2", AsksAgain: "Q1", Text: "Merge it?"})
		}, false},
	} {
		tk := &model.Task{}
		h := againHandler(t, tk, c.openReads)
		c.change(tk)
		var page strings.Builder
		data := h.data(context.Background(), tk)
		require.NoError(t, views.QuestionsPanel(data).Render(context.Background(), &page), name)
		assert.Equal(t, c.shown, strings.Contains(page.String(), "/questions/Q1/again"), name)
	}
}

// The question can be stored although the caller gets an error: the merge still ends it.
func TestAskAgain_MergedMeanwhileAndTheAnswerIsLost(t *testing.T) {
	desk, tk, post := againRig(t, 1)
	desk.EXPECT().AskAgain(mock.Anything, tk.ID.Hex(), "Q1").Return(nil, errors.New("no reply")).Once()
	code, _ := post()
	assert.Equal(t, http.StatusInternalServerError, code)
	require.Len(t, desk.ended, 1)
	assert.Equal(t, 4, desk.ended[0].Number)
}
