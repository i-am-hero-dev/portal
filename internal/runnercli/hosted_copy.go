package runnercli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/i-am-hero-dev/agents/keeper"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A hosted session of a task works in its own copy of the run's repo:
// runs/<TASK>/<name>, a clone on branch hero/<TASK> as an auto run has
// (clone.go). It starts at the newest commit of the default branch, or goes on
// from the task's branch when that has commits that are not merged. While the
// session lives, also while it is held for a Retry, the run holds the folder
// in runs.json. What happens to it afterwards is in hosted_finish.go.

// hostedCopy makes the copy and returns the folder the session works in.
func (l *Loop) hostedCopy(ctx context.Context, r *proto.Run) (string, error) {
	// The first copy of a big repo takes minutes: the hub hears that the run
	// is being prepared, and a run it ended is not prepared any further.
	report := l.hostedReport(ctx, r.ID)
	if _, err := report(model.RunPreparing, nil); err != nil {
		return "", err
	}
	prep, stop := l.beatPreparing(ctx, report, l.Log)
	defer stop()
	if err := l.keepers.evict(prep, r.TaskKey, r.ID); err != nil {
		return "", err
	}
	ws := l.workspace()
	folders, err := ws.PrepareClones(prep, r.ID, r.TaskKey, r.Repos, r.Merged...)
	if err == nil {
		err = ws.bringUpToDate(prep, r.ID, folders, r.Merged)
	}
	if err == nil {
		err = prepareOutDir(prep, folders)
	}
	if err != nil {
		return "", fmt.Errorf("could not prepare the copy of the repo: %w", err)
	}
	return sessionFolder(folders.Repos), nil
}

// sessionFolder is the copy itself, or the folder around several.
func sessionFolder(copies []string) string {
	if len(copies) == 1 {
		return copies[0]
	}
	return filepath.Dir(copies[0])
}

// worksInCopy: a session that an older runner started for the same run works
// in the scratch folder runs/<run>.
func worksInCopy(r *proto.Run, work string) bool {
	return !r.InFolder() && len(r.Repos) > 0 && filepath.Base(work) != r.ID
}

// heldBy lists the copies the run holds.
func (w *Workspace) heldBy(run string) ([]Folder, error) {
	fs, err := w.Reg.List()
	if err != nil {
		return nil, err
	}
	var out []Folder
	for i := range fs {
		if fs[i].Kind == KindClone && fs[i].LiveRun == run {
			out = append(out, fs[i])
		}
	}
	return out, nil
}

// foldersOf are the run folders fs as the clone functions take them.
func foldersOf(fs []Folder) Folders {
	var out Folders
	for i := range fs {
		out.Repos = append(out.Repos, fs[i].Path)
	}
	return out
}

// endCopies lets go of the copies of a session that never started.
func (w *Workspace) endCopies(ctx context.Context, run string, log *zap.Logger) {
	copies, err := w.heldBy(run)
	if err != nil {
		log.Warn("find the session's copy", zap.Error(err))
		return
	}
	ctx = context.WithoutCancel(ctx)
	for _, err = range w.FetchOut(ctx, foldersOf(copies)) {
		log.Warn("read the session's copy", zap.Error(err))
	}
	if err = w.releaseCopies(ctx, copies); err != nil {
		log.Warn("remove the session's copy", zap.Error(err))
	}
}

// releaseLeft frees the clones of runs that ended with an earlier runner
// process. Called before this process takes work; a session that outlived that
// process keeps its folder.
func (w *Workspace) releaseLeft() error {
	owners := keeperInventory(w.Cfg.DataDir)
	return w.Reg.Update(func(fs []Folder) []Folder {
		for i := range fs {
			if fs[i].Kind == KindClone && fs[i].LiveRun != "" && !keeperProtects(owners, fs[i].Path) {
				fs[i].LiveRun = ""
			}
		}
		return fs
	})
}

// agentGone waits until nothing can write in the session's folder any more:
// before that the host must not trust what it reads there.
func (p *keeperPool) agentGone(ctx context.Context, run string) error {
	for i := 0; ; i++ {
		live, err := inspectKeeper(p.data, run)
		if err == nil && !live || errors.Is(err, keeper.ErrVersion) && allExited(p.data, run) {
			return nil
		}
		if i == 50 || ctx.Err() != nil {
			return errors.Join(errors.New("the agent did not stop: its folder is left alone"), err)
		}
		sleepCtx(ctx, p.waits(run).exitPoll)
	}
}

func (p *keeperPool) copies(run string) []Folder {
	if p.ws == nil {
		return nil
	}
	copies, err := p.ws.heldBy(run)
	if err != nil {
		p.log.Warn("find the session's copy", zap.String("run", run), zap.Error(err))
	}
	return copies
}

// allExited: every keeper of the run wrote down its agent's exit. That file
// means the same in every protocol version.
func allExited(data, run string) bool {
	dirs, err := filepath.Glob(filepath.Join(keeperBase(data, run), "[0-9]*"))
	for _, dir := range dirs {
		if _, exitErr := keeper.ReadExit(dir); exitErr != nil {
			return false
		}
	}
	return err == nil && len(dirs) > 0
}

// commitsPast counts the commits made for the task (ownCommits) that are not in the default branch
// nor in any of the refs besides.
func commitsPast(ctx context.Context, f *Folder, besides ...string) (int, error) {
	base, err := defaultBranch(ctx, f.Checkout)
	if err != nil {
		return 0, err
	}
	past := []string{base}
	for _, ref := range besides {
		if _, err = Git(ctx, f.Checkout, "rev-parse", "--verify", "--quiet", ref); err == nil {
			past = append(past, ref)
		}
	}
	return ownCommits(ctx, f.Checkout, headRefs+f.Branch, past...)
}

// waiting counts the commits that did not arrive. The branch may be on GitHub
// while its pull request could not be opened: all its commits wait then.
func waiting(ctx context.Context, f *Folder) (int, error) {
	if f.Undelivered != "" {
		return commitsPast(ctx, f)
	}
	return unpushed(ctx, f)
}

// unpushed counts the commits only this machine has.
func unpushed(ctx context.Context, f *Folder) (int, error) {
	return commitsPast(ctx, f, "refs/remotes/origin/"+f.Branch)
}
