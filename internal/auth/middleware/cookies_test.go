package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// TestSetAfterLogin_SecureFollowsSwitch: the after_login cookie is Secure
// unless the switch was turned off (APP_ENV development/test).
func TestSetAfterLogin_SecureFollowsSwitch(t *testing.T) {
	t.Cleanup(func() { SetSecureCookies(true) })
	for _, secure := range []bool{true, false} {
		SetSecureCookies(secure)
		app := fiber.New()
		app.Get("/", func(c fiber.Ctx) error {
			SetAfterLogin(c, "/oauth/authorize?x=1")
			return c.SendStatus(http.StatusNoContent)
		})
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/", nil), dockertool.RequestLimit)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		cookies := resp.Cookies()
		require.Len(t, cookies, 1)
		require.Equal(t, secure, cookies[0].Secure)
		require.True(t, cookies[0].HttpOnly)
	}
}

func TestSecureCookies_DefaultsToTrue(t *testing.T) {
	require.True(t, SecureCookies())
}
