package questiontriage

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	anthropicclient "iamhero.dev/internal/llm/anthropic"
	taskmodel "iamhero.dev/internal/task/model"
)

// The server reads each request and hangs up, so the call may have been billed.
// Every request has its own reservation and keeps it; when the day has no room
// for the second try it is not sent. Both questions reach the owner.
func TestFlow_LostAnswersKeepTheirMoney(t *testing.T) {
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		posts.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	f := newFlow(t)
	f.tr.LLM = anthropicclient.NewSingleTry("stand-in", zap.NewNop())
	tk := f.task("DEMO-1")

	q := f.ask(tk, "a?")
	assert.True(t, q.WaitsForOwner())
	assert.Equal(t, taskmodel.TriageSkipped, q.Triage.Decision)
	assert.EqualValues(t, 2, posts.Load(), "one request per try of the activity")
	one := f.budget.spent() / 2
	assert.Greater(t, one, int64(1000), "each lost request keeps the most it could cost")

	// Room for one more request, not for its retry.
	f.budget.limit = f.budget.spent() + one + one/2
	q = f.ask(tk, "b?")
	assert.True(t, q.WaitsForOwner())
	assert.Equal(t, "the daily limit of the sorting is used up", q.Triage.Reason)
	assert.EqualValues(t, 3, posts.Load())
	assert.EqualValues(t, 3*one, f.budget.spent())
	assert.Equal(t, 2, f.inbox())
}
