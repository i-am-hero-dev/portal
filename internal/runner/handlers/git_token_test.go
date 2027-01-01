package handlers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/service/mocks/ops"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

func TestGitOperation_AMissingTokenIsQueuedAgain(t *testing.T) {
	missing := service.GitResult{Code: http.StatusConflict, Reason: "gone", NoToken: true}
	notFound := errx.NotFound("GitHub operation was not found")
	type second struct {
		poll, done bool
		out        service.GitResult
		err        error
	}
	for name, c := range map[string]struct {
		first  service.GitResult
		reads  []error // what the reads of the cache answer, in turn
		second []second
		want   int
	}{
		"the waiter left none": {first: missing, second: []second{{poll: true, err: notFound}, {}}, want: http.StatusAccepted},
		"gone before the hub read it": {reads: []error{ghinstall.ErrTokenNotCached},
			second: []second{{poll: true, err: notFound}, {}}, want: http.StatusAccepted},
		"queued by an earlier poll": {first: missing, second: []second{{poll: true}}, want: http.StatusAccepted},
		"the second try has it":     {first: missing, reads: []error{nil}, second: []second{{poll: true, done: true}}, want: http.StatusOK},
		"the second try has none either": {first: missing, second: []second{{poll: true, done: true, out: missing}},
			want: http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			jobs, rn := mocks.NewGitOperations(t), &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant", Name: "runner"}
			reads, id := mocks.NewGitTokens(t), uuid.NewString()
			h := &Handler{gitOps: jobs, gitTokens: reads, log: zap.NewNop()}
			for i, err := range c.reads {
				// The first read is of the first try, unless the waiter already said it left none.
				again := i > 0 || c.first.NoToken
				reads.EXPECT().GitOperationToken(mock.Anything, rn, mock.MatchedBy(func(in *service.GitOperation) bool {
					return in.ID == id && in.Kind == service.GitPull && in.Repo == "acme/repo" && in.Again == again
				})).Return(proto.PushToken{Token: "fixture-token"}, err).Once()
			}
			app := fiber.New()
			app.Post("/", func(fc fiber.Ctx) error {
				fc.SetContext(context.WithValue(fc.Context(), runnerCtxKey{}, rn))
				_, err := h.gitOperation(fc, &service.GitOperation{Kind: service.GitPull, Repo: "acme/repo"})
				var domain *errx.Error
				if errors.As(err, &domain) {
					return fiber.NewError(errx.HTTPStatus(err), err.Error())
				}
				return err
			})
			again := func(want bool) any {
				return mock.MatchedBy(func(in *service.GitOperation) bool { return in.ID == id && in.Again == want })
			}
			jobs.EXPECT().Status(mock.Anything, again(false), true).Return(c.first, true, nil).Once()
			for _, s := range c.second {
				jobs.EXPECT().Status(mock.Anything, again(true), s.poll).Return(s.out, s.done, s.err).Once()
			}
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(""))
			req.Header.Set(proto.GitOperationHeader, id)
			req.Header.Set(proto.GitPendingHeader, "1")
			res, err := app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			body, err := io.ReadAll(res.Body)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			require.Equal(t, c.want, res.StatusCode, string(body))
		})
	}
}
