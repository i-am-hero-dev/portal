package view

import (
	"context"
	"net/http"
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

	deliverymodel "iamhero.dev/internal/delivery/model"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

func TestQuestions_AConflictingPullRequest(t *testing.T) {
	oldHead, newHead := strings.Repeat("a", 40), strings.Repeat("b", 40)
	asked := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusInProgress,
		StatusHistory: []model.StatusChange{{To: model.StatusInProgress, ConflictBack: true, ChangedAt: asked.Add(time.Hour)}},
		Questions: []model.Question{{
			ID: "Q1", Text: "Merge it?", Recommended: "Merge it.", Kind: model.KindAccess, AskedAt: asked,
			MergePR: &model.PullRef{Repo: "Acme/Shop", Number: 4},
		}}}
	rec := &deliverymodel.Delivery{
		PRs:        []deliverymodel.PR{{Repo: "acme/shop", Number: 4, State: deliverymodel.PROpen, HeadSHA: oldHead}},
		AutoMerges: []deliverymodel.AutoMerge{{Repo: "acme/shop", Number: 4, SHA: oldHead, Outcome: deliverymodel.AutoMergeConflict}},
	}
	records, comments := viewmocks.NewDeliveryReader(t), mocks.NewCommentService(t)
	records.EXPECT().Get(mock.Anything, tk.ID).Return(rec, nil)
	var said []*model.Comment
	comments.EXPECT().ListByTask(mock.Anything, tk.ID.Hex()).RunAndReturn(listOf(&said))
	// The desk expects no call: a refused ACCEPT answers nothing.
	h := NewQuestionHandler(oneTask(t, tk), mocks.NewQuestionDesk(t), comments, nil, zap.NewNop()).WithDeliveries(records)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h.RegisterRoutes(app)
	shown := func(note string) {
		t.Helper()
		var out strings.Builder
		require.NoError(t, views.QuestionsPanel(h.data(t.Context(), tk)).Render(t.Context(), &out))
		page := out.String()
		assert.Contains(t, page, "ANSWER", "an answer in own words is still taken")
		if note == "" {
			assert.Contains(t, page, "q-ok")
			return
		}
		assert.Contains(t, page, note)
		assert.NotContains(t, page, "q-ok", "no button that accepts the merge")
		req := httptest.NewRequest(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/questions/Q1/answer", strings.NewReader("accept=1"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		assert.Equal(t, http.StatusConflict, res.StatusCode)
	}

	shown("conflicts with its base branch")
	rec.PRs[0].HeadSHA = newHead // pushed, not reviewed yet
	shown("no standing ok")
	said = []*model.Comment{{Type: model.CommentReview, CreatedAt: asked.Add(2 * time.Hour), Review: &model.Review{Verdict: model.ReviewOK, SHA: newHead}}}
	shown("")

	// With no conflict behind it, the head it has now still needs its ok and its build.
	tk.StatusHistory, rec.AutoMerges = nil, nil
	rec.PRs[0].Build = "build" // an earlier head had one: it starts after the ok
	shown("no passing build")
	rec.PRs[0].CI = &deliverymodel.CIResult{Check: "build"}
	shown("failed build")
	rec.PRs[0].CI.Passed = true
	shown("no passing build") // green, and no look has confirmed it yet
	rec.PRs[0].Gate = &deliverymodel.MergeGate{SHA: newHead, Build: "build", BuildKnown: true, Built: true}
	shown("")
	said = nil
	shown("no standing ok")
	rec.PRs[0].State = deliverymodel.PRClosed
	shown("closed without a merge")
}

// listOf answers with what said holds at the time of the call.
func listOf(said *[]*model.Comment) func(context.Context, string) ([]*model.Comment, error) {
	return func(context.Context, string) ([]*model.Comment, error) { return *said, nil }
}
