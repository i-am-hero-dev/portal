package runnercli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The end of a hosted session that worked in a copy of a repo: its commits are
// read out of the copy into the checkout or mirror, delivered, and the task
// goes to review. Then the copy is removed. It stays when it holds something
// that is nowhere else, or commits that were not delivered; the run then says
// why on the task.

// closeWork reads the commits out of the session's copy and saves how it
// ended, before the hub hears of the exit: a runner that stops after that goes
// on from here. It returns the reason of a session that ended well and left
// its changes uncommitted, so its task stays out of review.
func (p *keeperPool) closeWork(ctx context.Context, run string, finished bool) string {
	copies := p.copies(run)
	if len(copies) == 0 {
		return ""
	}
	if err := p.agentGone(ctx, run); err != nil {
		return ""
	}
	p.ws.FetchOut(ctx, foldersOf(copies)) // read again, with its errors, by deliverCopies
	loose, known, fresh := false, true, 0
	for i := range copies {
		f, err := p.ws.Reg.Find(copies[i].Path)
		if err != nil {
			return ""
		}
		n, err := waiting(ctx, f)
		known = known && f.Fetched && err == nil
		loose, fresh = loose || f.Uncommitted, fresh+n
		f.Finished, f.Fresh = finished, n
		if err = p.ws.Reg.Put(f); err != nil {
			p.log.Warn("save how the session ended", zap.String("run", run), zap.Error(err))
		}
	}
	if finished && known && fresh == 0 && loose {
		return "the session committed nothing on its branch; its changes stay in its folder and the task stays out of review"
	}
	return ""
}

// endSessionFolder finishes the folder the session worked in and removes
// everything else the run had. It returns where the owner can continue.
func (p *keeperPool) endSessionFolder(ctx context.Context, run, id string, finished bool) (string, error) {
	copies := p.copies(run)
	if len(copies) == 0 {
		if err := p.endScratch(ctx, run, finished); err != nil {
			return "", err
		}
		return p.cleanupKeeping(run, id)
	}
	if err := p.agentGone(ctx, run); err != nil {
		return "", err
	}
	p.deliverCopies(ctx, run, copies, finished)
	if ctx.Err() != nil {
		return "", ctx.Err() // the runner stops: its next start goes on here
	}
	return p.cleanupCopies(ctx, run, id, copies)
}

// cleanupCopies stops the test services, files the conversation, then removes
// what the run had. The services go first, while the session is still saved: a
// teardown takes minutes, and a runner that stops meanwhile goes on here. The
// folder is reported also when the copy goes: a take-over makes it again, at
// the same path and commit.
func (p *keeperPool) cleanupCopies(ctx context.Context, run, id string, copies []Folder) (string, error) {
	dropKit(p.data, run, p.log)
	if err := p.ctx.Err(); err != nil {
		return "", err
	}
	// A hub that is out of reach cancels ctx too: this machine is cleaned then.
	ctx = context.WithoutCancel(ctx)
	kept := sessionFolder(foldersOf(copies).Repos)
	keepErr := p.keepConversation(run, id, kept)
	if keepErr != nil {
		kept = ""
		if errors.Is(keepErr, os.ErrNotExist) || errors.Is(keepErr, errNoConversation) {
			keepErr = nil // no turn was started: nothing to continue
		} else {
			keepErr = fmt.Errorf("%w: %w", errNotKept, keepErr)
		}
	}
	if err := p.cleanup(run, id); err != nil {
		return "", err
	}
	if err := p.ws.releaseCopies(ctx, copies); err != nil {
		p.log.Warn("remove the session's copy", zap.String("run", run), zap.Error(err))
	}
	return kept, keepErr
}

// deliverCopies delivers the commits and the result files of a session that
// ended well and hands its task over. Why commits stay is saved with the folder and on the run.
func (p *keeperPool) deliverCopies(ctx context.Context, run string, copies []Folder, finished bool) {
	log := p.log.With(zap.String("run", run))
	for _, err := range p.ws.FetchOut(ctx, foldersOf(copies)) {
		log.Warn("read the session's copy", zap.Error(err))
	}
	delivered, stuck, loose := 0, 0, false
	attached := !finished || p.attachResults(ctx, run, outDir(foldersOf(copies)))
	for i := range copies {
		f, err := p.ws.Reg.Find(copies[i].Path)
		if err != nil {
			log.Warn("find the session's copy", zap.Error(err))
			stuck++
			continue
		}
		n, why := p.deliverCopy(ctx, run, f, finished)
		if ctx.Err() != nil {
			return
		}
		if why != "" {
			stuck++
			log.Warn("commits of the session were not delivered", zap.String("folder", f.Path), zap.String("reason", why))
		}
		if why == "" && i == 0 && !attached {
			why = "a result file was not attached to the task"
			stuck++
		}
		f.Undelivered, loose = why, loose || f.Uncommitted
		if err = p.ws.Reg.Put(f); err != nil {
			log.Warn("save why the commits stay", zap.Error(err))
		}
		delivered += n
	}
	if !finished || stuck > 0 || (delivered == 0 && loose) {
		return
	}
	p.handOver(ctx, run, delivered == 0)
}

// deliverCopy returns how many commits the session left, and why they are only
// on this machine ("" = they are not).
func (p *keeperPool) deliverCopy(ctx context.Context, run string, f *Folder, finished bool) (n int, why string) {
	switch {
	case !f.Fetched:
		why = "the session's folder could not be read"
	case finished:
		var err error
		if n, err = waiting(ctx, f); err != nil {
			why = "its commits could not be counted: " + err.Error()
		} else if n = max(n, f.Fresh); n == 0 {
			return 0, ""
		}
	default:
		left, err := waiting(ctx, f)
		switch {
		case err != nil:
			why = "its commits could not be counted: " + err.Error()
		case left == 0:
			return 0, ""
		default:
			why = fmt.Sprintf("the session did not finish, commits that wait: %d", left)
		}
	}
	if why != "" {
		why = trimReason("not delivered: " + why + "; kept in " + f.Path)
		d := &proto.Delivery{Repo: f.Repo, Branch: f.Branch, NeedsPR: why}
		if err := retryDelivery(ctx, func() error { return p.hub.Deliver(ctx, run, d) }); err != nil {
			p.log.Warn("say why the commits stay", zap.String("run", run), zap.Error(err))
		}
		return n, why
	}
	base, err := defaultBranch(ctx, f.Checkout)
	if err != nil {
		return n, err.Error()
	}
	why, err = p.ws.deliverFolder(ctx, p.hub, run, p.titleOf(run), f, base, p.ws.Cfg.hostedDelivery())
	if err != nil {
		p.log.Warn("deliver the session's commits", zap.String("run", run), zap.Error(err))
	}
	return n, why
}

// titleOf is the task's title as the session was started with; "" for a session
// that an older runner started.
func (p *keeperPool) titleOf(run string) string {
	row, err := p.recordOf(run)
	if err != nil {
		return ""
	}
	return row.Spec.Options["title"]
}

// releaseCopies lets go of the copies and removes those that hold nothing
// that is not elsewhere. A run that took one meanwhile keeps it.
func (w *Workspace) releaseCopies(ctx context.Context, copies []Folder) error {
	if len(copies) == 0 {
		return nil
	}
	errs := []error{w.Reg.Update(func(fs []Folder) []Folder {
		for i := range fs {
			for j := range copies {
				if fs[i].Path == copies[j].Path && fs[i].LiveRun == copies[j].LiveRun {
					fs[i].LiveRun, fs[i].LastUsed = "", w.Now()
				}
			}
		}
		return fs
	})}
	for i := range copies {
		f, err := w.Reg.Find(copies[i].Path)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !f.Fetched || f.Uncommitted || f.Undelivered != "" {
			continue
		}
		if n, uerr := unpushed(ctx, f); uerr != nil || n > 0 {
			continue
		}
		ok, err := w.Reg.Reserve(f.Path)
		if err == nil && ok {
			if err = w.deleteFolder(ctx, io.Discard, f, false); err != nil {
				err = errors.Join(err, w.Reg.Unreserve(f.Path))
			}
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
