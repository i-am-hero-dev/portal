package runnercli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"iamhero.dev/pkg/utc"
)

// handoffKeep is how long the folder of an ended hosted session waits for its
// owner after it was last used.
const handoffKeep = 14 * 24 * time.Hour

// cleanupKeeping is cleanup for a session its owner may continue by hand. It
// returns the folder that stayed, "" when there is nothing to continue. The
// agent has exited. The folder steps aside while cleanup deletes everything
// the run had, then goes back: the conversation names files by that path.
func (p *keeperPool) cleanupKeeping(run, session string) (string, error) {
	if !runIDRe.MatchString(run) || !sessionRe.MatchString(session) {
		return "", p.cleanup(run, session)
	}
	unlock, err := lockHandoffs(p.data)
	if err != nil {
		return "", errors.Join(p.cleanup(run, session), fmt.Errorf("%w: %w", errNotKept, err))
	}
	defer unlock()
	h, err := loadHandoff(p.data, session)
	if err == nil && h.Moving {
		err = h.moveBack(p.data, session) // an earlier clean-up stopped half way
	}
	if err != nil && !errors.Is(err, errNoHandoff) {
		return "", errors.Join(p.cleanup(run, session), fmt.Errorf("%w: %w", errNotKept, err))
	}
	work := filepath.Join(p.data, "runs", run)
	if err = p.keepConversation(run, session, work); err != nil {
		cleanErr := errors.Join(p.cleanup(run, session), dropHandoff(p.data, session))
		// No conversation (Codex, or no turn was started): nothing to keep.
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errNoConversation) {
			return "", cleanErr
		}
		return "", errors.Join(cleanErr, fmt.Errorf("%w: %w", errNotKept, err))
	}
	aside := filepath.Join(p.data, "handoffs", session)
	h = &handoff{Run: run, Moving: true, Process: thisProcess}
	if err = h.save(p.data, session); err == nil {
		err = os.Rename(work, aside)
	}
	if err != nil {
		return "", errors.Join(p.cleanup(run, session), dropHandoff(p.data, session), fmt.Errorf("%w: %w", errNotKept, err))
	}
	cleanErr := p.cleanup(run, session)
	if err = os.Rename(aside, work); err != nil {
		return "", errors.Join(cleanErr, fmt.Errorf("%w: %w", errNotKept, err))
	}
	h.Moving, h.Process = false, ""
	if err = h.save(p.data, session); err != nil {
		return "", errors.Join(cleanErr, fmt.Errorf("%w: %w", errNotKept, err))
	}
	if cleanErr != nil {
		return "", cleanErr
	}
	return work, nil
}

func dropHandoff(data, session string) error {
	if err := os.Remove(handoffPath(data, session)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// errNotKept: the session was cleaned up, but cannot be continued by hand.
var errNotKept = errors.New("keep the session for take over")

// keepConversation files the conversation where the owner's claude looks for
// it. Claude names that place after the folder with links resolved; in the
// sandbox the same folder is mounted by its plain path.
func (p *keeperPool) keepConversation(run, session, work string) error {
	cfg := &Config{}
	if p.ws != nil {
		cfg = p.ws.Cfg
	}
	owner, err := cfg.ownerClaudeDir()
	if err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(work)
	if err != nil {
		return err
	}
	if haveSession(owner, real, session) { // an earlier cleanup got this far
		return checkConversation(sessionFile(owner, real, session), session)
	}
	config := filepath.Join(p.data, "claude", run)
	err = copySessionTo(config, work, owner, real, session, checkConversation)
	if errors.Is(err, os.ErrNotExist) && real != work {
		err = copySessionTo(config, real, owner, real, session, checkConversation)
	}
	return err
}

// openHandoff is where herdr opens the take-over of a hosted session: the
// folder its agent worked in, with the conversation in login (the Claude
// folder the owner chose). runID owns the folder until release, which does
// nothing once a later run has taken it.
func (w *Workspace) openHandoff(runID, session, login string) (folder string, release func() error, err error) {
	data := w.Cfg.DataDir
	unlock, err := lockHandoffs(data)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	h, err := loadHandoff(data, session)
	if err != nil {
		return "", nil, err
	}
	if err = h.settle(data, session); err != nil {
		return "", nil, err
	}
	folder = filepath.Join(data, "runs", h.Run)
	real, err := filepath.EvalSymlinks(folder)
	if err != nil || h.Moving {
		return "", nil, errNoHandoff
	}
	if err = w.Cfg.sessionInLogin(login, real, session); err != nil {
		return "", nil, err
	}
	// Once the owner has had it open, a record cut off by a crash of their own
	// claude must not lock them out; Claude skips it.
	err = checkConversation(sessionFile(login, real, session), session)
	if err != nil && (!h.Opened || !errors.Is(err, errCutConversation)) {
		return "", nil, fmt.Errorf("nothing was opened: %w", err)
	}
	if !h.Opened {
		if err = disarmGit(folder); err != nil {
			return "", nil, err
		}
	}
	h.Opened, h.LiveRun, h.Process = true, runID, thisProcess
	if err = h.save(data, session); err != nil {
		return "", nil, err
	}
	return folder, func() error { return releaseHandoff(data, session, runID) }, nil
}

func releaseHandoff(data, session, runID string) error {
	unlock, err := lockHandoffs(data)
	if err != nil {
		return err
	}
	defer unlock()
	h, err := loadHandoff(data, session)
	if err != nil {
		return err
	}
	if h.LiveRun != runID || h.Process != thisProcess {
		return nil // a later run has it open
	}
	h.LiveRun, h.Process = "", ""
	return h.save(data, session)
}

// disarmGit renames a repository the agent made in its folder. Its config can
// name programs (core.fsmonitor) that git starts on a plain status, which the
// owner's claude runs as it opens. Nothing is deleted: the owner can look at
// it and rename it back. A folder can also be a bare repository itself.
func disarmGit(folder string) error {
	names := []string{".git"}
	if _, err := os.Lstat(filepath.Join(folder, "objects")); err == nil {
		names = append(names, "HEAD")
	}
	for _, n := range names {
		p := filepath.Join(folder, n)
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.Rename(p, p+"-from-agent-"+utc.Now().Format("20060102150405")); err != nil {
			return fmt.Errorf("set the agent's git folder aside: %w", err)
		}
	}
	return nil
}

// sweepHandoffs removes the folders of sessions nobody continued. One that is
// open now stays, however old. The conversation stays in the owner's Claude
// folder, which Claude tidies by itself.
func (w *Workspace) sweepHandoffs(now time.Time) []SweepResult {
	files, err := filepath.Glob(handoffPath(w.Cfg.DataDir, "*"))
	if err != nil {
		return nil
	}
	var out []SweepResult
	for _, f := range files {
		if res := w.sweepHandoff(filepath.Base(f[:len(f)-len(".json")]), now); res != nil {
			out = append(out, *res)
		}
	}
	return out
}

// sweepHandoff decides and deletes under one lock, so an opening comes either
// before (and the folder stays) or after (and finds nothing to open).
func (w *Workspace) sweepHandoff(session string, now time.Time) *SweepResult {
	data := w.Cfg.DataDir
	unlock, err := lockHandoffs(data)
	if err != nil {
		return nil
	}
	defer unlock()
	h, err := loadHandoff(data, session)
	if err != nil {
		return nil
	}
	res := &SweepResult{Path: filepath.Join(data, "runs", h.Run)}
	if err = h.settle(data, session); err != nil {
		res.Reason = trimReason("interrupted clean-up: " + err.Error())
		return res
	}
	if h.LiveRun != "" || h.Moving || now.Sub(h.Used) < handoffKeep {
		return nil
	}
	res.Removed, res.Reason = true, "nobody continued this session for 14 days"
	if err = errors.Join(os.RemoveAll(res.Path), dropHandoff(data, session)); err != nil {
		res.Removed, res.Reason = false, trimReason("remove failed: "+err.Error())
	}
	return res
}
