package github

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/signature"
)

func sign(secret, body string) string { return signature.Sign([]byte(secret), []byte(body)) }

func TestWebhook_Signature(t *testing.T) {
	body := `{"action":"opened","repository":{"full_name":"alice/portal"}}`
	cases := []struct {
		name, secret, sig string
		want              int
	}{
		{"valid", "s3", sign("s3", body), 200},
		{"wrong secret", "s3", sign("other", body), 401},
		{"no header", "s3", "", 401},
		{"no secret configured", "", sign("", body), 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
				return c.SendStatus(errx.HTTPStatus(err))
			}})
			NewWebhook(tc.secret, nil, zap.NewNop()).Register(app)
			req := httptest.NewRequest("POST", WebhookPath, strings.NewReader(body))
			req.Header.Set("X-Hub-Signature-256", tc.sig)
			req.Header.Set("X-GitHub-Event", "issues")
			resp, err := app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }() // test response, nothing to report
			assert.Equal(t, tc.want, resp.StatusCode)
		})
	}
}
