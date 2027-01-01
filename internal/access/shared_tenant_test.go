package access_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/hookpair"
	"iamhero.dev/internal/runner"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// The tries of a code are a person's: switching the tenant gives no new ones,
// and one member's typos do not lock the others out.
func TestSharedTenant_CodeTriesAreCountedPerPerson(t *testing.T) {
	e := newEnv(t)
	in := func(tenantID, person string) context.Context {
		return actor.WithPerson(tenant.Set(context.Background(), tenantID), person)
	}
	flows := map[string]struct {
		limited error
		try     func(ctx context.Context) error
	}{
		"runner": {runner.ErrRateLimited, func(ctx context.Context) error {
			_, err := e.runner.Pending(ctx, "AAAA-BBBB")
			return err
		}},
		"computer": {hookpair.ErrRateLimited, func(ctx context.Context) error {
			_, err := e.hook.Pending(ctx, "AAAA-BBBB")
			return err
		}},
	}
	for name, f := range flows {
		t.Run(name, func(t *testing.T) {
			var err error
			for range 200 {
				if err = f.try(in("team", "bob")); errors.Is(err, f.limited) {
					break
				}
			}
			require.ErrorIs(t, err, f.limited)
			require.ErrorIs(t, f.try(in("bob", "bob")), f.limited)
			require.NotErrorIs(t, f.try(in("team", "carol")), f.limited)
		})
	}

	t.Run("access page", func(t *testing.T) {
		letters := devicelogin.UserCodeAlphabet
		n := 0
		page := func(tenantID, person string) string {
			// A new code each time: one code has a limit of its own.
			code := "CCCC-DD" + string(letters[n/len(letters)]) + string(letters[n%len(letters)])
			n++
			req := httptest.NewRequest(http.MethodGet, "/settings/access/code?code="+code, nil)
			req.Header.Set("X-Test-User", tenantID)
			req.Header.Set("X-Test-Person", person)
			return e.do(t, req).body
		}
		const refused = "Too many"
		for range 20 {
			page("team", "dave")
		}
		require.Contains(t, page("team", "dave"), refused)
		assert.Contains(t, page("dave", "dave"), refused)
		assert.NotContains(t, page("team", "erin"), refused)
	})
}
