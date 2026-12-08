package runnercli

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"iamhero.dev/internal/runner/model"
)

// maxReported is how many removal results go with a hello; folders go up
// to maxReportedFolders, so every folder gets its task and PR state for the
// sweep (HERO-168 review: 40 left the rest never swept). The hub accepts
// up to 200 of each.
const (
	maxReported        = 40
	maxReportedFolders = 200
)

// Folders lists the run folders with their state for the hello (HERO-178),
// the same states `iamhero runner folders` prints.
func (w *Workspace) Folders(ctx context.Context) []model.FolderStatus {
	fs, err := w.Reg.List()
	if err != nil {
		return nil
	}
	out := make([]model.FolderStatus, 0, len(fs))
	for i := range fs {
		if len(out) == maxReportedFolders {
			break
		}
		f := &fs[i]
		facts, _ := w.facts(ctx, f.Path)
		state := model.FolderIdle
		switch {
		case facts.Live:
			state = model.FolderLive
		case facts.Dirty:
			state = model.FolderDirty
		case facts.Merged:
			state = model.FolderMerged
		}
		out = append(out, model.FolderStatus{Path: f.Path, TaskKey: f.TaskKey, Repo: f.Repo, State: state})
	}
	return out
}

// removals keeps the results of the owner's removal requests until the
// next hello reports them; the last maxReported stay so the page keeps
// showing them across hellos.
type removals struct {
	mu  sync.Mutex
	out []model.RemoveResult
	// kept is the last sweep's reason per folder path (HERO-168).
	kept map[string]string
}

// keptReason is the last sweep's reason for keeping path, or "".
func (r *removals) keptReason(path string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.kept[path]
}

// apply runs the requests with the CLI's manual rules and records each
// outcome; a refusal's reason is the rules' own words.
func (r *removals) apply(ctx context.Context, w *Workspace, reqs []model.RemoveRequest) {
	for _, q := range reqs {
		res := model.RemoveResult{Path: q.Path, At: time.Now().UTC()}
		err := w.Remove(ctx, io.Discard, q.Path, q.Discard)
		var kept *KeptError
		switch {
		case err == nil:
			res.Removed, res.Reason = true, "removed by the owner"
		case errors.As(err, &kept):
			res.Reason = kept.Reason
		default:
			res.Reason = trimReason(err.Error())
		}
		r.mu.Lock()
		r.out = append(r.out, res)
		if len(r.out) > maxReported {
			r.out = r.out[len(r.out)-maxReported:]
		}
		r.mu.Unlock()
	}
}

func (r *removals) list() []model.RemoveResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]model.RemoveResult(nil), r.out...)
}
