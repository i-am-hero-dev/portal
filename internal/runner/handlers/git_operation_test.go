package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/service/mocks/ops"
	"iamhero.dev/pkg/dockertool"
)

func TestGitOperation_QueuesAndPollsWithAuthenticatedRunner(t *testing.T) {
	jobs := mocks.NewGitOperations(t)
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant", Name: "runner"}
	h := &Handler{gitOps: jobs}
	app := fiber.New()
	app.Post("/", func(c fiber.Ctx) error {
		c.SetContext(context.WithValue(c.Context(), runnerCtxKey{}, rn))
		_, err := h.gitOperation(c, &service.GitOperation{Kind: service.GitAccess, Repo: "owner/repo"})
		return err
	})
	id := uuid.NewString()
	for _, poll := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
		req.Header.Set(proto.GitOperationHeader, id)
		want := http.StatusAccepted
		if poll {
			req.Header.Set(proto.GitPendingHeader, "1")
			want = http.StatusOK
		}
		jobs.EXPECT().Status(mock.Anything, &service.GitOperation{ID: id, RunnerID: rn.ID, TenantID: rn.TenantID,
			RunnerName: rn.Name, Kind: service.GitAccess, Repo: "owner/repo"}, poll).
			Return(service.GitResult{Access: &proto.RepoAccess{App: true}}, poll, nil).Once()
		res, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, res.Body.Close())
		require.Equal(t, want, res.StatusCode)
		require.Equal(t, "no-store", res.Header.Get("Cache-Control"))
	}
}
