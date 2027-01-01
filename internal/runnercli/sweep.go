package runnercli

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/taskkey"
)

// SweepResult is the sweep's verdict on one folder.
type SweepResult struct {
	Path    string
	Removed bool
	Reason  string
}

// Sweep applies the automatic removal rules (Decide, not manual) to every
// run folder (HERO-168). closed maps task keys to a closed status (done or cancelled) as
// the hub reported them; a task not in it counts as open. A folder whose
// path is gone from disk is forgotten. After a removal the merged branch
// hero/<TASK> is deleted from the checkout (never an unmerged one), and
// `git worktree prune` tidies the checkouts.
//
// prs maps task keys to "closed" when GitHub closed every PR of the task
// without a merge: the branch is abandoned, its folder goes and it stays.
// merged has the merged PRs per task key. That a PR was merged says nothing of
// commits made after it, so the branch as it is now must be part of that merge
// (mergedInto). Without that proof the folder and the branch stay.
func (w *Workspace) Sweep(ctx context.Context, closed, prs map[string]string, merged map[string][]proto.MergedBranch) []SweepResult {
	fs, err := w.Reg.List()
	if err != nil {
		return []SweepResult{{Reason: "read runs.json: " + err.Error()}}
	}
	var out []SweepResult
	checkouts := map[string]bool{}
	owners := keeperInventory(w.Cfg.DataDir)
	for i := range fs {
		f := fs[i]
		if f.LiveRun != "" || keeperProtects(owners, f.Path) {
			out = append(out, SweepResult{Path: f.Path, Reason: "session lease has not been released"})
			continue
		}
		if _, serr := os.Stat(f.Path); os.IsNotExist(serr) {
			if derr := w.Reg.Drop(f.Path); derr == nil {
				out = append(out, SweepResult{Path: f.Path, Removed: true, Reason: "already gone from disk: forgotten"})
			}
			continue
		}
		tip := branchTip(ctx, &f) // before the look: a commit made since then keeps the branch
		facts, _ := w.folderFacts(ctx, f.Path, owners)
		st := closed[f.TaskKey]
		facts.TaskClosed = taskmodel.IsClosed(st)
		if facts.TaskClosed && !facts.Merged {
			facts.Merged = w.mergedInto(ctx, "", f.Repo, f.Branch, f.Checkout, merged[f.TaskKey]).has(ctx, f.Checkout, tip)
		}
		facts.Abandoned = st == taskmodel.StatusCancelled || prs[f.TaskKey] == "closed" && f.Undelivered == ""
		d := Decide(facts, false, false)
		if !d.Remove {
			out = append(out, SweepResult{Path: f.Path, Reason: keptReason(d.Reason, &f, facts)})
			continue
		}
		// Take it under the registry lock: a run that took the folder after
		// the look above wins (HERO-168 review).
		if ok, rerr := w.Reg.Reserve(f.Path); rerr != nil || !ok {
			out = append(out, SweepResult{Path: f.Path, Reason: "a run took it meanwhile"})
			continue
		}
		if derr := w.deleteFolder(ctx, io.Discard, &f, false); derr != nil {
			_ = w.Reg.Unreserve(f.Path) //nolint:errcheck // best effort: the reason below is what counts
			out = append(out, SweepResult{Path: f.Path, Reason: trimReason("remove failed: " + derr.Error())})
			continue
		}
		res := SweepResult{Path: f.Path, Removed: true, Reason: d.Reason}
		if facts.Merged && taskkey.IsBranch(f.Branch) && tip != "" && tip == branchTip(ctx, &f) {
			// -D is safe here: all of the branch is merged and nobody moved it
			// since the look (-d would compare with whatever HEAD the owner
			// has). Only our hero/ branches, and "--" before the name.
			if _, berr := Git(ctx, f.Checkout, "branch", "-D", "--", f.Branch); berr == nil {
				res.Reason += "; branch " + f.Branch + " deleted"
			}
		}
		checkouts[f.Checkout] = true
		out = append(out, res)
	}
	for c := range checkouts {
		_, _ = Git(ctx, c, "worktree", "prune") //nolint:errcheck // tidying only; a failure leaves stale admin files
	}
	return append(out, w.sweepHandoffs(w.Now())...)
}

// branchTip is the commit of the folder's branch in the checkout, "" when it
// cannot be read.
func branchTip(ctx context.Context, f *Folder) string {
	tip, _ := Git(ctx, f.Checkout, "rev-parse", "--verify", "--quiet", headRefs+f.Branch+"^{commit}") //nolint:errcheck // see above
	return tip
}

// keptReason adds the date a merged folder goes, so the page says when.
func keptReason(reason string, f *Folder, facts Facts) string {
	if facts.TaskClosed && (facts.Merged || facts.Abandoned) && facts.Idle < facts.Retention {
		return fmt.Sprintf("%s: removed after %s", reason, f.LastUsed.Add(facts.Retention).Format("Jan 2"))
	}
	return reason
}

// sweepEvery is how often serve sweeps; the first sweep runs sweepFirst
// after start, so a restart loop does not sweep on every start.
const (
	sweepEvery = 24 * time.Hour
	sweepFirst = 10 * time.Minute
)

// record puts a sweep's outcome where the page shows it: removals as
// results, kept reasons on the folders (keptBy).
func (r *removals) record(res []SweepResult, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kept = map[string]string{}
	for _, s := range res {
		if s.Removed {
			r.out = append(r.out, model.RemoveResult{Path: s.Path, Removed: true, Reason: "swept: " + s.Reason, At: now})
		} else if s.Path != "" {
			r.kept[s.Path] = s.Reason
		}
	}
	if len(r.out) > maxReported {
		r.out = r.out[len(r.out)-maxReported:]
	}
}
