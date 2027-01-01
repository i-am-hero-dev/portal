//go:build night

package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func (e *sendEnv) losing(f func(*proto.CommandRequest) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lose = f
}

func (e *sendEnv) ingesting(f func(*proto.SessionBatch) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ingest = f
}

// serve answers the runner with the real hub services.
func (e *sendEnv) serve(runs *service.Runs) {
	events := service.SessionEvents{Runs: e.runs, Store: e.cmds.Store.(*storage.SessionStore)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx := proto.WithLeaseEpoch(req.Context(), e.run.LeaseEpoch)
		id := path.Base(path.Dir(req.URL.Path)) // of the run, most often e.run
		var out any
		var err error
		in := json.NewDecoder(req.Body)
		switch path.Base(req.URL.Path) {
		case "events":
			defer e.tell()
			var b proto.SessionBatch
			if err = in.Decode(&b); err == nil {
				e.mu.Lock()
				arrived := e.ingest
				e.mu.Unlock()
				if arrived != nil && arrived(&b) {
					http.Error(w, "try later", http.StatusServiceUnavailable)
					return
				}
				out, err = events.Ingest(ctx, e.rn, id, b)
			}
		case "commands":
			defer e.tell()
			var q proto.CommandRequest
			if err = in.Decode(&q); err == nil {
				if q.Op == proto.CommandIdle && e.refuses() {
					http.Error(w, "try later", http.StatusServiceUnavailable)
					return
				}
				out, err = e.cmds.Exchange(ctx, e.rn, id, &q)
				e.mu.Lock()
				drop := e.lose != nil && e.lose(&q)
				e.mu.Unlock()
				if drop {
					http.Error(w, "reply lost", http.StatusBadGateway)
					return
				}
			}
		case "relaunch":
			if e.relaunching != nil {
				e.relaunching()
			}
			var r *model.Run
			if r, err = runs.Relaunch(ctx, e.rn, id); err == nil {
				out = proto.Run{ID: id, LeaseEpoch: r.LeaseEpoch, TaskKey: r.TaskKey, Title: r.Title, MCPToken: r.MCPToken, Goal: e.goal(), Start: proto.StartOf(r)}
			}
		case "report":
			defer e.tell()
			var q proto.Report
			var r *model.Run
			if err = in.Decode(&q); err == nil {
				r, err = runs.Report(ctx, e.rn, id, &runner.Report{Number: q.Number, KeeperIssue: q.KeeperIssue, KeeperSession: q.KeeperSession, State: q.State, SessionID: q.SessionID, Folder: q.Folder, ExitCode: q.ExitCode, Error: q.Error, LimitUntil: q.LimitUntil})
			}
			if err == nil {
				out = proto.ReportReply{Cancel: r.CancelRequested, State: r.State, Last: r.LastReport}
				if e.reported != nil && e.reported(&q, r.State) {
					http.Error(w, "reply lost", http.StatusBadGateway)
					return
				}
			}
		case "push-token", "pull-token":
			out = proto.PushToken{Token: "planted"} // GitHub is a folder here
		case "open-pr":
			var q proto.OpenPRRequest
			var d *model.Delivery
			if err = in.Decode(&q); err == nil {
				if d, err = runs.OpenPR(ctx, e.rn, id, q.Repo, q.Head, q.Base); err == nil {
					out = proto.Delivery{Repo: d.Repo, Branch: d.Branch, By: d.By, PRURL: d.PRURL, PRNumber: d.PRNumber}
				}
			}
		case "delivery":
			var q proto.Delivery
			if err = in.Decode(&q); err == nil {
				out, err = struct{}{}, runs.Deliver(ctx, e.rn, id, &model.Delivery{Repo: q.Repo, Branch: q.Branch, By: q.By, NeedsPR: q.NeedsPR, PRURL: q.PRURL, PRNumber: q.PRNumber})
			}
		case "handover":
			var q proto.Handover
			if err = in.Decode(&q); err == nil {
				out, err = struct{}{}, runs.Handover(ctx, e.rn, id, q.NoCommits)
			}
		case "approval":
			defer e.tell()
			var q proto.ApprovalExchange
			out = proto.ApprovalReply{}
			if err = in.Decode(&q); err == nil && e.approvals != nil {
				out, err = e.approvals.Exchange(ctx, e.rn, id, &q)
				if q.Op == proto.ApprovalSync && len(q.Pending) > 0 && err == nil {
					e.syncs.Add(1)
				}
			}
		default:
			out = struct{}{}
		}
		if err != nil {
			code := http.StatusConflict
			if errors.Is(err, runner.ErrRunNotFound) {
				code = http.StatusNotFound
			}
			if errors.Is(err, runner.ErrStaleEpoch) {
				w.Header().Set(proto.LeaseHeader, "stale")
				e.staled.Add(1)
			}
			http.Error(w, err.Error(), code)
			return
		}
		if err = json.NewEncoder(w).Encode(out); err != nil {
			e.t.Log(err)
		}
	}))
	e.t.Cleanup(srv.Close)
	e.hub = srv.URL
}

func (e *sendEnv) person() context.Context {
	return actor.WithPerson(tenant.Set(context.Background(), e.rn.TenantID), "alice")
}

func (e *sendEnv) web(text string) service.WebCommand {
	return service.WebCommand{Run: e.run.ID.Hex(), ID: bson.NewObjectID().Hex(), Text: text, Epoch: e.run.LeaseEpoch}
}

// A retry can arrive between the loss report and the runner entering hold.
// Buffer one tick for that case. Only the selected run listens on it.
func notifyRetry(e *sendEnv) { e.retryTick = make(chan time.Time, 1) }

func (e *sendEnv) retryOnWeb(press service.WebCommand) {
	e.t.Helper()
	require.NoError(e.t, e.cmds.RetryOnWeb(e.person(), press))
	select {
	case e.retryTick <- utc.Now():
	default:
		e.t.Fatal("missing retry clock or previous retry not consumed")
	}
}

func (e *sendEnv) state(id string) string {
	list, _, err := e.cmds.Store.SentCommands(context.Background(), &model.Run{ID: e.run.ID, TenantID: e.rn.TenantID})
	require.NoError(e.t, err)
	for i := range list {
		if list[i].ID == id {
			return list[i].State
		}
	}
	return ""
}

func (e *sendEnv) fresh() *model.Run {
	r, err := e.runs.Get(context.Background(), e.rn.TenantID, e.run.ID)
	require.NoError(e.t, err)
	return r
}

// waitForHub checks durable state on the test goroutine, including when the
// response was lost. The buffered notification covers a write between the
// check and the select. There is one waiter per sendEnv.
func (e *sendEnv) waitForHub(cond func() bool, limit time.Duration) bool {
	end := time.After(limit)
	for !cond() {
		select {
		case <-e.news():
		case <-end:
			return cond()
		}
	}
	return true
}

func (e *sendEnv) executed(id string) {
	e.t.Helper()
	if !e.waitForHub(func() bool { return e.state(id) == proto.CommandExecuted }, 30*time.Second) {
		e.t.Fatalf("command stays %s; agent:\n%s", e.state(id), e.log())
	}
}

func (e *sendEnv) finishes() {
	e.t.Helper()
	last := e.web("please finish")
	require.NoError(e.t, e.cmds.SendOnWeb(e.person(), last))
	e.cleaned()
	require.Equal(e.t, proto.CommandExecuted, e.state(last.ID))
	require.NoDirExists(e.t, filepath.Join(e.cfg.DataDir, "runs", e.run.ID.Hex()))
}

func (e *sendEnv) cleaned() *model.Run {
	e.t.Helper()
	if !e.waitForHub(func() bool { return e.fresh().State == model.RunCleaned }, 40*time.Second) {
		e.t.Fatalf("run stays %s; agent:\n%s", e.fresh().State, e.log())
	}
	return e.fresh()
}

// refuses reports whether refuseIdle is there and not closed yet.
func (e *sendEnv) refuses() bool {
	select {
	case <-e.refuseIdle:
		return false
	default:
		return e.refuseIdle != nil
	}
}
