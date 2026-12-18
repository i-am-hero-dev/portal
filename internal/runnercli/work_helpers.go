package runnercli

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"go.uber.org/zap"

	"fmt"
	"path/filepath"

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
			return HostEndpoint{}, fmt.Errorf("the project's model endpoint is refused: %w", err)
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

// beatPreparing heartbeats "preparing" every Beat until stop is called. The
// returned context ends when the hub says the run is gone (stopped,
// deadline, revoked), so the preparation and the start stop with it.
func (l *Loop) beatPreparing(ctx context.Context, report func(string, *int) (*proto.ReportReply, error), log *zap.Logger) (pctx context.Context, stop func()) {
	var once sync.Once
	inner, cancel := context.WithCancel(ctx)
	quit := make(chan struct{})
	stop = func() { once.Do(func() { close(quit) }) }
	go func() {
		t := time.NewTicker(l.Beat)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return
			case <-inner.Done():
				return
			case <-t.C:
				rep, err := report(model.RunPreparing, nil)
				if errors.Is(err, ErrRunGone) || (err == nil && rep != nil && rep.Cancel) {
					log.Warn("the run ended while it was being prepared")
					cancel()
					return
				}
			}
		}
	}()
	return inner, stop
}

// cleanup ends the run on this machine: the scratch folder is removed,
// repo folders are marked idle and stay until the removal rules let them
// go. Then the hub hears "cleaned": the runner is done with the run.
func (l *Loop) cleanup(ctx context.Context, runID string, ws *Workspace, folders Folders, log *zap.Logger) {
	if folders.Scratch != "" {
		if err := os.RemoveAll(folders.Scratch); err != nil {
			log.Error("remove scratch folder", zap.Error(err))
			return
		}
	}
	if err := ws.Release(folders); err != nil {
		log.Error("release run folders", zap.Error(err))
	}
	if _, err := l.Hub.Report(ctx, runID, &proto.Report{State: model.RunCleaned, Folder: folders.Main()}); err != nil && !errors.Is(err, ErrRunGone) {
		log.Warn("report cleaned", zap.Error(err))
	}
}

// reported is what a run's reports carry about it (its folder and Claude
// session), shared by work and its preparing heartbeat.
type reported struct {
	mu                    sync.Mutex
	folder, session, step string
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
