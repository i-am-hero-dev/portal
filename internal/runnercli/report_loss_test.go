package runnercli

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// However often the loss of an agent is sent, it is one report: it has one number,
// and no heartbeat goes between its tries, or the hub would drop a loss that it
// has not seen yet.
func TestKeeperIssue_OneLossIsOneReport(t *testing.T) {
	t.Parallel()
	beat := make(chan error, 1)
	var c *Client
	c, got := countingHub(t, 0, func(w http.ResponseWriter, rep proto.Report, call int) bool {
		if call == 2 {
			go func() {
				_, err := c.Readopt(t.Context(), "run", 7)
				beat <- err
			}()
		}
		lose := rep.KeeperIssue != "" && call <= 6 // the 5th and later are of the second outer try
		if lose {
			reset(t, w)
		}
		return lose
	})
	_, err := c.Readopt(t.Context(), "run", 7)
	require.NoError(t, err)
	require.NoError(t, c.keeperIssueAfter(proto.WithLeaseEpoch(t.Context(), 7), t.TempDir(), "run", "session", model.KeeperLost, 10*time.Millisecond))
	require.NoError(t, <-beat)
	all := got()
	require.Len(t, all, 8)
	for _, rep := range all[1:7] {
		assert.Equal(t, all[1], rep)
	}
	assert.Empty(t, all[7].KeeperIssue, "the heartbeat")
	assert.Greater(t, all[7].Number, all[6].Number)
}

// The hub knows a higher number. A loss that may have been applied is not sent as
// a new one: the session may have been retried since.
func TestKeeperIssue_ALossThatMayBeAppliedKeepsItsNumber(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		lost  bool // the first try was not answered with 200
		code  int  // 0 = the connection broke
		calls int
	}{"the first try is answered": {false, 0, 2}, "its answer was lost": {true, 0, 2}, "the hub failed": {true, 500, 2}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, got := countingHub(t, utc.Now().Add(time.Hour).UnixMicro(), func(w http.ResponseWriter, _ proto.Report, call int) bool {
				switch {
				case !tc.lost || call != 1:
					return false
				case tc.code != 0:
					w.WriteHeader(tc.code)
				default:
					reset(t, w)
				}
				return true
			})
			c.numbered.Store(true)
			require.NoError(t, c.keeperIssueAfter(proto.WithLeaseEpoch(t.Context(), 7), t.TempDir(), "run", "session", model.KeeperLost, 10*time.Millisecond))
			all := got()
			require.Len(t, all, tc.calls)
			if tc.lost {
				assert.Equal(t, all[0].Number, all[1].Number)
			} else {
				assert.Greater(t, all[1].Number, all[0].Number)
			}
		})
	}
}

// The clock went back before this start of the runner. Readopt brings the hub's
// number, so a loss that fails once is still above it and is applied.
func TestKeeperIssue_AfterReadoptIsAboveTheHubsNumber(t *testing.T) {
	t.Parallel()
	last := utc.Now().Add(time.Hour).UnixMicro()
	c, got := countingHub(t, last, func(w http.ResponseWriter, rep proto.Report, call int) bool {
		if rep.KeeperIssue == "" || call != 3 {
			return false
		}
		w.WriteHeader(http.StatusInternalServerError)
		return true
	})
	_, err := c.Readopt(t.Context(), "run", 7)
	require.NoError(t, err)
	require.NoError(t, c.keeperIssueAfter(proto.WithLeaseEpoch(t.Context(), 7), t.TempDir(), "run", "session", model.KeeperLost, 10*time.Millisecond))
	all := got()
	require.Len(t, all, 4, "the lease twice, the loss twice")
	assert.Greater(t, all[2].Number, last)
	assert.Equal(t, all[2], all[3])
}
