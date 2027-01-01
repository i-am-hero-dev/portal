package view

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// The add form refuses a vault: link another member already added, instead of
// storing a second row that opens for neither of them.
func TestLinkAdd_AnotherMembersVaultLink(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), TenantID: "team", Links: []model.Link{{URL: "vault:notes/a.md", ByPerson: "alice"}}}
	saved := 0
	svc := oneTask(t, tk)
	svc.EXPECT().Update(mock.Anything, tk.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, in *task.UpdateInput) (*model.Task, error) {
		saved++
		tk.Links = *in.Links
		return tk, nil
	})
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(actor.WithPerson(tenant.Set(c.Context(), "team"), "bob"))
		return c.Next()
	})
	NewLinkHandler(svc, zap.NewNop()).RegisterRoutes(app)
	post := func(form string) int {
		req := httptest.NewRequest("POST", "/tasks/"+tk.ID.Hex()+"/links", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode
	}
	assert.Equal(t, 409, post("url=+vault:notes/a.md+"))
	assert.Zero(t, saved)
	assert.Equal(t, 200, post("url=vault:notes/b.md"))
	assert.Equal(t, 1, saved)
}
