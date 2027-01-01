package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// Days of a failing hub on a fake clock: no limit of time ends the wait.
func TestQAResult_WaitsAsLongAsTheHubFails(t *testing.T) {
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
	for name, res := range map[string]*qamodel.Result{"walk": {Commit: "c"}, "no walk": {NotRun: "why"}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &Loop{Cfg: &Config{DataDir: t.TempDir()}, qaAgain: time.Hour}
				require.NoError(t, RequestRestart(l.Cfg.DataDir))
				var sent []string
				hub := mocks.NewQaPoster(t)
				hub.EXPECT().PostQAResult(mock.Anything, runA, mock.Anything).RunAndReturn(
					func(_ context.Context, _ string, body json.RawMessage) error {
						sent = append(sent, string(body))
						switch n := len(sent); {
						case n > 48:
							return nil
						case n > 1:
							assert.False(t, l.restartDue(), "the computer goes on taking work")
						}
						return hubSays([]int{http.StatusServiceUnavailable, http.StatusTooManyRequests}[len(sent)%2], "later")
					})
				w := &qaWalk{l: l, r: &proto.Run{ID: runA}, hub: hub, log: zap.NewNop()}
				require.NoError(t, w.send(t.Context(), res))
				require.Len(t, sent, 49)
				assert.Equal(t, sent[0], sent[48], "the same bytes")
				assert.True(t, l.restartDue(), "the restart goes on once the hub has it")
			})
		})
	}
}
