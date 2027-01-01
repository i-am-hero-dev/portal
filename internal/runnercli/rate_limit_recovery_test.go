package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/providers/claude/client"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

type hubFunc func(path string, body []byte) (status int, reply any)

func (f hubFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	code, reply := f(r.URL.Path, body)
	out, err := json.Marshal(reply)
	header := http.Header{"Retry-After": {"90"}}
	if code == http.StatusConflict {
		header.Set(proto.LeaseHeader, "stale")
	}
	return &http.Response{StatusCode: code, Header: header, Body: io.NopCloser(strings.NewReader(string(out))), Request: r}, err
}

func funcPool(t *testing.T, f hubFunc) *keeperPool {
	t.Helper()
	c := NewClient("http://hub.test", "paired")
	c.http.Transport = f
	return &keeperPool{hub: c, log: zap.NewNop(), data: t.TempDir(), host: &host.Host{}}
}

// At a restart one refused loss goes on beside the others, with a heartbeat of its own.
func TestAdoption_ARefusedLossHoldsNobodyUp(t *testing.T) {
	for name, first := range map[string]int{"refused": busy, "perhaps applied": http.StatusInternalServerError} {
		t.Run(name, func(t *testing.T) { adoptionWithARefusedLoss(t, first) })
	}
}

// The first try of the slow loss gets first; it is refused after that for a minute.
func adoptionWithARefusedLoss(t *testing.T, first int) {
	synctest.Test(t, func(t *testing.T) {
		began, beats, told := utc.Now(), 0, map[string]time.Duration{}
		var numbers []int64 // of the slow loss
		var sent []time.Duration
		var refused []int // which sends the hub refused
		p := funcPool(t, func(path string, body []byte) (int, any) {
			var rep proto.Report
			require.NoError(t, json.Unmarshal(body, &rep))
			if rep.KeeperIssue == "" {
				beats++
			} else if strings.Contains(path, "slow") {
				sent = append(sent, utc.Now().Sub(began))
				numbers = append(numbers, rep.Number)
				code := first
				if len(numbers) > 1 {
					code = busy
				}
				if len(numbers) == 1 || utc.Now().Sub(began) < time.Minute {
					if code == busy {
						refused = append(refused, len(sent)-1)
					}
					return code, nil
				}
			}
			return http.StatusOK, proto.ReportReply{State: model.RunRunning}
		})
		a := &adoption{c: p.hub, data: p.data, log: zap.NewNop(), beats: t.Context()}
		for _, run := range []string{"slow", "other"} {
			a.lost(grant{run: run, id: "session", epoch: 7}, model.KeeperLost, func() { told[run] = utc.Now().Sub(began) })
		}
		require.Contains(t, told, "other")
		require.LessOrEqual(t, told["other"], time.Second, "only the ordinary pause of the first was before it")
		p.hub.later.Wait()
		require.Contains(t, told, "slow")
		require.GreaterOrEqual(t, beats, 3, "its lease was renewed meanwhile")
		for _, i := range refused {
			require.GreaterOrEqual(t, sent[i+1]-sent[i], 90*time.Second, "send %d came before the time the hub named", i+1)
		}
		if first != busy {
			require.Equal(t, numbers[0], numbers[len(numbers)-1], "one loss is one report")
		}
	})
}

// A Stop ends the wait of a Retry for its credentials: no agent is started.
func TestHold_StopEndsARefusedRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var receipts []string
		p := funcPool(t, func(path string, body []byte) (int, any) {
			var q proto.CommandRequest
			require.NoError(t, json.Unmarshal(body, &q))
			switch {
			case q.Op == proto.CommandNext:
				return http.StatusOK, proto.CommandReply{Grant: true, Command: &proto.SessionCommand{ID: "c", Kind: proto.CommandRetry}}
			case q.Op == proto.CommandReceipt:
				receipts = append(receipts, q.State)
				return http.StatusOK, proto.CommandReply{}
			}
			return busy, nil // the credentials
		})
		p.launch = func(context.Context, *proto.Run, string, string) (client.SessionConfig, error) {
			t.Error("an agent is started")
			return client.SessionConfig{}, nil
		}
		stop := make(chan struct{})
		time.AfterFunc(30*time.Second, func() { close(stop) })
		began := utc.Now()
		ctx := untilStop(beaten(proto.WithLeaseEpoch(t.Context(), 7)), stop)
		again, err := p.takeRetry(ctx, &followed{run: "run", id: "session", epoch: 7})
		require.NoError(t, err)
		require.False(t, again)
		require.Equal(t, 30*time.Second, utc.Now().Sub(began))
		require.Equal(t, []string{proto.CommandFailed}, receipts)
	})
}

// The first command waits as long as the hub refuses it and the run lives: then it is sent
// once. A Stop or a newer lease, told to the heartbeat, ends the start without it.
func TestFirstCommand_OutlastsARateLimit(t *testing.T) {
	for name, c := range map[string]struct {
		beat       proto.ReportReply
		beatCode   int
		dispatched int
	}{
		"renewed":     {proto.ReportReply{State: model.RunPreparing}, http.StatusOK, 1},
		"stopped":     {proto.ReportReply{State: model.RunPreparing, Cancel: true}, http.StatusOK, 0},
		"stale lease": {proto.ReportReply{}, http.StatusConflict, 0},
		"silent hub":  {proto.ReportReply{}, http.StatusInternalServerError, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				opens, nexts := 0, 0
				p := funcPool(t, func(path string, body []byte) (int, any) {
					var q proto.CommandRequest
					require.NoError(t, json.Unmarshal(body, &q))
					switch q.Op {
					case proto.CommandOpen:
						if opens++; opens <= 2 || c.beatCode == http.StatusInternalServerError {
							return busy, nil
						}
					case proto.CommandNext:
						nexts++
					case "":
						return c.beatCode, c.beat
					}
					return http.StatusOK, proto.CommandReply{}
				})
				l := &Loop{Hub: p.hub, Beat: 20 * time.Second, Log: zap.NewNop()}
				start, stop := l.beatStart(proto.WithLeaseEpoch(t.Context(), 7), limitedRun)
				defer stop()
				err := p.firstCommand(start, &proto.Run{ID: limitedRun}, "session", "keeper")
				require.Equal(t, c.dispatched == 1, err == nil, "%v", err)
				require.Equal(t, c.dispatched, nexts)
			})
		})
	}
}
