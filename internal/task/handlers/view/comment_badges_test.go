package view

import (
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/model"
)

// The comments tab brings the badges of the other tabs. Without them it opens
// anyway and the nav asks for them itself.
func TestCommentsTab_BringsTheBadges(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-7"}
	path := "/tasks/" + tk.ID.Hex() + "/tab/comments"
	asks := `hx-get="/tasks/` + tk.ID.Hex() + `/tab/nav?active=comments" hx-trigger="load"`
	open := func(b TabBadges) string {
		app := fiber.New()
		NewCommentHandler(noComments(t, tk), oneTask(t, tk), zap.NewNop(), WithTabBadges(b)).RegisterRoutes(app)
		return get(t, app, path)
	}

	seen := newSeenBadges(t, tk)
	body := open(seen.mock)
	assert.Contains(t, body, "2 new room lines since you last opened this tab")
	assert.NotContains(t, body, asks)
	assert.Equal(t, []string{"comments"}, seen.active)
	assert.Equal(t, []bool{true}, seen.marks, "the shown comments count as seen")

	broken := viewmocks.NewTabBadges(t)
	broken.EXPECT().Badges(mock.Anything, tk.ID.Hex(), tk.Key, "comments", true).Return(nil, errors.New("no database"))
	assert.Contains(t, open(broken), asks)
	assert.Contains(t, open(nil), asks)
}
