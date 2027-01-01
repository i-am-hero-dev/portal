package runnercli

import (
	"context"

	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"

	"iamhero.dev/internal/runner/proto"
)

func (l *Loop) herdr() *Herdr {
	if l.Herdr != nil {
		return l.Herdr
	}
	return &Herdr{}
}

// endpoint is the project's (from the lease), else this machine's.
func (l *Loop) endpoint(r *proto.Run) (HostEndpoint, error) {
	if r.EndpointBase != "" && r.EndpointKey != "" {
		ep := HostEndpoint{Base: r.EndpointBase, Key: r.EndpointKey}
		if err := checkEndpoint(ep); err != nil { // the hub's value is checked like a typed one
			return HostEndpoint{}, hopeless{fmt.Errorf("the project's model endpoint is refused: %w", err)}
		}
		return ep, nil
	}
	if ep, err := LoadHostEndpoint(); err == nil {
		return ep, nil
	}
	name := l.Cfg.Name
	project, _, _ := cutDash(r.TaskKey)
	return HostEndpoint{}, fmt.Errorf("no model endpoint for project %s on runner %s: set one on Settings → Runners or run iamhero runner endpoint set", project, name)
}

func cutDash(key string) (before, after string, found bool) {
	for i := range len(key) {
		if key[i] == '-' {
			return key[:i], key[i+1:], true
		}
	}
	return key, "", false
}

// configDir is the run's own Claude config folder (sessions, settings).
func (l *Loop) configDir(runID string) string {
	return filepath.Join(l.Cfg.DataDir, "claude", runID)
}

// beating calls beat every Beat until stop is called, whatever the hub
// answers. After stop no beat is on its way: none reaches the hub after the
// state that is reported next.
func (l *Loop) beating(beat func()) (stop func()) {
	quit, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTicker(l.Beat)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-t.C:
				beat()
			}
		}
	}()
	return func() { close(quit); <-ended }
}

// beatPreparing heartbeats "preparing" every Beat until stop is called. The
// returned context ends when the hub says the run is gone (stopped,
// deadline, revoked), so the preparation and the start stop with it. stop
// waits for a heartbeat on its way: it must not reach the hub after the state
// that is reported next.
func (l *Loop) beatPreparing(ctx context.Context, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) (pctx context.Context, stop func()) {
	return l.beatState(ctx, model.RunPreparing, report, log)
}

// beatState is beatPreparing for any state that lasts.
func (l *Loop) beatState(ctx context.Context, state string, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) (pctx context.Context, stop func()) {
	var once sync.Once
	inner, cancel := context.WithCancel(ctx)
	quit := make(chan struct{})
	ended := make(chan struct{})
	stop = func() {
		once.Do(func() { close(quit) })
		<-ended
	}
	go func() {
		defer close(ended)
		t := time.NewTicker(l.Beat)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-inner.Done():
				return
			case <-t.C:
				rep, err := report(state, nil)
				if runEnded(err) || (err == nil && rep != nil && rep.Cancel) {
					log.Warn("the hub ended the run", zap.String("state", state))
					cancel()
					return
				}
			}
		}
	}()
	return inner, stop
}

// cleanup ends the run on this machine: the scratch folder is removed,
// worktrees with nothing left to lose too, other repo folders are marked idle and
// stay until the removal rules let them go. Then the hub hears "cleaned": the runner is done with the run.
func (l *Loop) cleanup(ctx context.Context, runID string, ws *Workspace, folders Folders, at string, log *zap.Logger) {
	if folders.Scratch != "" {
		if err := os.RemoveAll(folders.Scratch); err != nil {
			log.Error("remove scratch folder", zap.Error(err))
			return
		}
	}
	if err := ws.Release(folders); err != nil {
		log.Error("release run folders", zap.Error(err))
	} else if gone := ws.dropEnded(ctx, folders, log); len(gone) > 0 {
		log.Info("removed the worktrees of the run", zap.Strings("removed", gone))
	}
	if _, err := l.Hub.Report(ctx, runID, &proto.Report{State: model.RunCleaned, Folder: at}); err != nil && !runEnded(err) {
		log.Warn("report cleaned", zap.Error(err))
	}
}

// reported is what a run's reports carry about it (its folder and Claude
// session), shared by work and its preparing heartbeat.
type reported struct {
	mu                    sync.Mutex
	folder, session, step string
	limit                 *time.Time // the agent waits for a usage limit until then
	// trail is the auto run's steps as data; it has its own lock.
	trail stepTrail
}

// setStep records where the auto run is; the next report carries it.
func (r *reported) setStep(s string) {
	r.mu.Lock()
	r.step = s
	r.mu.Unlock()
}

func (r *reported) getStep() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.step
}

// setLimit is limitWait.show.
func (r *reported) setLimit(until *time.Time) {
	r.mu.Lock()
	r.limit = until
	r.mu.Unlock()
}

func (r *reported) getLimit() *time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.limit
}

func (r *reported) get() (folder, session string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.folder, r.session
}

func (r *reported) setFolder(f string) {
	r.mu.Lock()
	r.folder = f
	r.mu.Unlock()
}

func (r *reported) setSession(s string) {
	r.mu.Lock()
	r.session = s
	r.mu.Unlock()
}
