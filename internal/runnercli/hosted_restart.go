package runnercli

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"github.com/i-am-hero-dev/agents/transport"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// finishEnded finishes sessions that ended while an earlier runner process was
// stopping: the hub has their exit, but nobody delivered or cleaned up.
// Those in later are still being opened, see openLater.
func (p *keeperPool) finishEnded(owners []keeperOwner, later map[string]error) {
	if p == nil || p.host == nil {
		return
	}
	for i := range owners {
		o := &owners[i]
		_, followed := p.busy.Load(o.run)
		if _, waits := later[o.run]; followed || waits {
			continue // it goes on
		}
		p.wg.Add(1)
		p.busy.Store(o.run, true)
		go func() {
			defer p.wg.Done()
			defer p.busy.Delete(o.run)
			p.finish(o)
		}()
	}
}

func (p *keeperPool) finish(o *keeperOwner) {
	if !o.hosted || o.lostIssue == "" || o.backend == model.CodexPipeline {
		return
	}
	row, err := p.recordOf(o.run)
	if err != nil {
		return
	}
	epoch, err := strconv.ParseInt(row.Spec.Options["leaseEpoch"], 10, 64)
	if err != nil {
		return
	}
	if err := p.finishOne(proto.WithLeaseEpoch(p.ctx, epoch), o.run, row.Spec.ID, epoch); err != nil {
		p.log.Warn("finish a session of an earlier runner", zap.String("run", o.run), zap.Error(err))
	}
}

func (p *keeperPool) finishOne(ctx context.Context, run, id string, epoch int64) error {
	beat, cancel := context.WithTimeout(ctx, 5*time.Second)
	reply, err := p.hub.Readopt(beat, run, epoch)
	cancel()
	copies := p.copies(run)
	if runEnded(err) && len(copies) > 0 {
		return p.keepCopies(ctx, run, id, copies)
	}
	if err != nil {
		return err // the next start looks again
	}
	if reply.State != model.RunExited {
		return nil
	}
	finished := len(copies) > 0 && copies[0].Finished
	return p.cleanAndReport(ctx, run, id, finished)
}

// keepCopies ends a session whose run the hub has closed: it takes no commits
// and no reason any more, so they are only read out and kept here.
func (p *keeperPool) keepCopies(ctx context.Context, run, id string, copies []Folder) error {
	for _, err := range p.ws.FetchOut(ctx, foldersOf(copies)) {
		p.log.Warn("read the session's copy", zap.String("run", run), zap.Error(err))
	}
	for i := range copies {
		f, err := p.ws.Reg.Find(copies[i].Path)
		if err != nil {
			return err
		}
		if n, err := unpushed(ctx, f); err != nil || n > 0 {
			f.Undelivered = "the run was closed before they were delivered"
			if err = p.ws.Reg.Put(f); err != nil {
				return err
			}
		}
	}
	_, err := p.cleanupCopies(ctx, run, id, copies)
	return err
}

// evictWait is in seconds: a teardown and a delivery.
const evictWait = 8 * 60

// evict frees the copies of the task that an earlier run holds. The hub gives
// a task one live run at a time, so by now it has closed that one, for example
// after this machine slept. Its agent is stopped and its commits stay here. A
// run that is being delivered right now is waited for.
func (p *keeperPool) evict(ctx context.Context, task, newRun string) error {
	if p == nil || p.ws == nil || p.host == nil {
		return nil
	}
	fs, err := p.ws.Reg.List()
	if err != nil {
		return err
	}
	held := map[string][]Folder{}
	for i := range fs {
		if f := fs[i]; f.TaskKey == task && f.Kind == KindClone && runIDRe.MatchString(f.LiveRun) && f.LiveRun != newRun {
			held[f.LiveRun] = append(held[f.LiveRun], f)
		}
	}
	for run, copies := range held {
		for i := 0; ; i++ {
			if _, busy := p.busy.Load(run); !busy {
				break
			}
			if i == evictWait || ctx.Err() != nil {
				return fmt.Errorf("run %s still works in the task's folder", run)
			}
			sleepCtx(ctx, time.Second)
		}
		if len(p.copies(run)) == 0 {
			continue // it finished by itself
		}
		row, err := p.recordOf(run)
		if err != nil {
			continue // not a session of this pool: PrepareClones says who holds it
		}
		id := row.Spec.ID
		if err = p.endAgent(ctx, run, id, row.Spec.Options["backend"] == SandboxDocker); err != nil {
			return fmt.Errorf("run %s still works in the task's folder: %w", run, err)
		}
		if err = p.keepCopies(ctx, run, id, copies); err != nil && !errors.Is(err, errNotKept) {
			return err
		}
	}
	return nil
}

// endAgent stops the agent of a closed run at its keeper: after a runner
// restart no host has the session any more.
func (p *keeperPool) endAgent(ctx context.Context, run, id string, docker bool) error {
	dirs, err := filepath.Glob(filepath.Join(keeperBase(p.data, run), "[0-9]*"))
	if err != nil {
		return err
	}
	for _, sig := range []string{keeper.SigTerminate, keeper.SigKill} {
		var errs []error
		for _, dir := range dirs {
			if _, exitErr := keeper.ReadExit(dir); exitErr == nil {
				continue
			}
			if err = signalKeeper(ctx, dir, sig, p.waits(run).signal); err != nil {
				errs = append(errs, err)
			}
		}
		if err = errors.Join(p.agentGone(ctx, run), errors.Join(errs...)); err == nil {
			break
		}
	}
	if gone := p.agentGone(ctx, run); gone != nil {
		return errors.Join(gone, err)
	}
	if docker { // its box can outlive the keeper
		return transport.Engine{}.RemoveKeptSandbox(ctx, id)
	}
	return nil
}

func signalKeeper(ctx context.Context, dir, sig string, timeout time.Duration) error {
	call, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Past the journal's end the keeper says where that is; from there it has
	// nothing to replay.
	conn, err := keeper.Attach(call, dir, math.MaxInt64)
	var end *keeper.CursorError
	if errors.As(err, &end) {
		conn, err = keeper.Attach(call, dir, end.Last)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	_, _, err = conn.Signal(call, newUUID(), sig)
	return err
}

// recordOf is the saved session of a run.
func (p *keeperPool) recordOf(run string) (*host.Record, error) {
	reg, err := host.OpenRegistry(filepath.Join(p.data, "keeper-registry"))
	if err != nil {
		return nil, err
	}
	rows, _ := reg.Load() // damaged records are reported elsewhere
	for i := range rows {
		if rows[i].Spec.Options["runID"] == run {
			return &rows[i], nil
		}
	}
	return nil, errors.New("the saved session is gone")
}

// forget deletes the saved session no host has.
func (p *keeperPool) forget(id string) error {
	reg, err := host.OpenRegistry(filepath.Join(p.data, "keeper-registry"))
	if err != nil {
		return err
	}
	return reg.Delete(id)
}
