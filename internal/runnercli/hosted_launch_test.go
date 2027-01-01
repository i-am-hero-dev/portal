package runnercli

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A run whose agent did not start is told to the hub as exited and as cleaned:
// an exited one is still live there and keeps its place.
func TestLaunchHosted_AFailedStartEndsTheRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lost    bool // the hub's first answer is lost
		running bool // an agent may still be there
		want    []string
	}{
		"nothing is left":          {want: []string{model.RunExited, model.RunCleaned}},
		"a lost answer":            {lost: true, want: []string{model.RunExited, model.RunExited, model.RunCleaned}},
		"its agent may still work": {running: true, want: []string{model.RunExited}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var got []string
			p, cfg, r := lifecyclePool(t, func(rep *proto.Report) (proto.ReportReply, int) {
				mu.Lock()
				defer mu.Unlock()
				got = append(got, rep.State)
				if c.lost && len(got) == 1 {
					return proto.ReportReply{}, http.StatusBadGateway
				}
				return proto.ReportReply{State: rep.State}, http.StatusOK
			})
			if c.running { // a keeper whose state cannot be read
				dir := filepath.Join(keeperBase(cfg.DataDir, r.ID), "1")
				require.NoError(t, os.MkdirAll(dir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "keeper.json"), []byte("{"), 0o600))
			}
			r.MCPToken = "" // refused before anything is started
			l := Loop{keepers: p, Hub: p.hub, Cfg: cfg, Log: p.log, HubURL: "https://example.com", Beat: time.Minute}
			l.launchHosted(t.Context(), r)
			mu.Lock()
			defer mu.Unlock()
			require.Equal(t, c.want, got)
		})
	}
}
