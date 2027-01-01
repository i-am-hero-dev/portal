package entitlements_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
)

// fragmentsPerPage is what one task page costs besides the page itself,
// measured in a browser: the lazy blocks, the sidebar and the tab strip.
const fragmentsPerPage = 20

// A user who opens 30 task pages in one minute is browsing, not abusing: no
// request of the pages answers 429, because the page fragments have a budget
// of their own.
func TestRateLimit_ThirtyTaskPagesInAMinuteAreNeverRefused(t *testing.T) {
	app := rateApp(t, model.PlanFree, entitlements.NewMemoryRateLimiter(nil)) // web 300 / min, fragments 1200
	page := map[string]string{"X-Tenant": "u1"}
	frag := map[string]string{"X-Tenant": "u1", "HX-Request": "true"}
	for p := 0; p < 30; p++ {
		require.Equal(t, http.StatusOK, hit(t, app, "GET", "/tasks", page, "").StatusCode, "page %d", p+1)
		for f := 0; f < fragmentsPerPage; f++ {
			require.Equal(t, http.StatusOK, hit(t, app, "GET", "/tasks", frag, "").StatusCode, "page %d fragment %d", p+1, f+1)
		}
	}
}

// The fragment budget is 4 times the web one and then it refuses, so a script
// that sends the htmx header cannot run past 5 times the plan's web limit.
func TestRateLimit_FragmentBudgetIsBoundedAndSeparate(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil)) // web 120 / min
	frag := map[string]string{"X-Tenant": "u1", "HX-Request": "true"}
	for i := 0; i < 480; i++ {
		require.Equal(t, http.StatusOK, hit(t, app, "GET", "/tasks", frag, "").StatusCode, "fragment %d", i+1)
	}
	resp := hit(t, app, "GET", "/tasks", frag, "")
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Contains(t, string(resp.Body), `class="t-form-error"`)
	assert.Equal(t, http.StatusOK, hit(t, app, "GET", "/tasks", map[string]string{"X-Tenant": "u1"}, "").StatusCode,
		"the pages themselves still have their own budget")
}

// Only a GET is a fragment: an htmx form post counts with the pages.
func TestRateLimit_HTMXPostIsNotAFragment(t *testing.T) {
	app := rateApp(t, model.PlanDemo, entitlements.NewMemoryRateLimiter(nil))
	h := map[string]string{"X-Tenant": "u1", "HX-Request": "true"}
	for i := 0; i < 120; i++ {
		require.Equal(t, http.StatusOK, hit(t, app, "POST", "/tasks", h, "").StatusCode)
	}
	assert.Equal(t, http.StatusTooManyRequests, hit(t, app, "POST", "/tasks", h, "").StatusCode)
}
