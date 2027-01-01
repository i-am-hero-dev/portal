package runnercli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The commit under review is looked for again after a refusal, and the run beats meanwhile.
func TestCloneWhileBeating_WaitsForTheCommitUnderReview(t *testing.T) {
	repos := newLimitedRepos(t)
	var beats atomic.Int32
	repos.refuse = func(call int) string {
		if call != 3 { // the two clones are made, the lookup of the commit is refused
			return ""
		}
		beats.Store(0)
		return "1"
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if body, err := io.ReadAll(q.Body); err == nil && strings.Contains(string(body), "preparing") {
			beats.Add(1)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	l := &Loop{Hub: NewClient(srv.URL, "paired"), Work: repos.Workspace, Log: zap.NewNop(), Beat: 100 * time.Millisecond}
	head := run(t, gitRepo(t), "rev-parse", "HEAD")
	r := reviewOfBoth()
	r.ID, r.ReviewTasks, r.ReviewCommit = bson.NewObjectID().Hex(), []string{"DEMO-1"}, head
	require.NoError(t, l.cloneWhileBeating(proto.WithLeaseEpoch(t.Context(), 3), r, t.TempDir()))
	assert.Empty(t, r.NotCloned)
	assert.Equal(t, "acme/one", r.Repos[0])
	require.GreaterOrEqual(t, len(repos.calls), 4)
	assert.GreaterOrEqual(t, repos.calls[3].Sub(repos.calls[2]), time.Second)
	assert.Positive(t, beats.Load())
}
