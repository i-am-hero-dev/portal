package runnercli

import (
	"context"
	"io"

	"go.uber.org/zap"
)

// dropEnded removes the worktrees of a run that has ended, however it ended, and
// returns them. One stays while it holds anything that is nowhere else: changes, new
// files, or commits that are neither on GitHub nor in the default branch. The branch
// stays, and the task's next run makes the worktree again. Clones are the sweep's: a
// person takes the run of an agent over in them.
func (w *Workspace) dropEnded(ctx context.Context, f Folders, log *zap.Logger) (gone []string) {
	owners := keeperInventory(w.Cfg.DataDir)
	for _, path := range f.Repos {
		facts, own := w.folderFacts(ctx, path, owners)
		if own == nil || own.Kind != KindWorktree || !facts.IsOurs || facts.Live || facts.Dirty {
			continue
		}
		if !facts.Merged && !onGitHub(ctx, own) {
			continue
		}
		if ok, err := w.Reg.Reserve(path); err != nil || !ok {
			continue // another run took it meanwhile
		}
		// Without --force git refuses one that was changed since the look.
		if err := w.deleteFolder(ctx, io.Discard, own, false); err != nil {
			log.Warn("remove the worktree of an ended run", zap.String("folder", path), zap.Error(err))
			if err = w.Reg.Unreserve(path); err != nil {
				log.Warn("give the worktree back", zap.String("folder", path), zap.Error(err))
			}
			continue
		}
		gone = append(gone, path)
	}
	return gone
}

// onGitHub: every commit of the folder's branch was in some branch of origin when
// this machine last fetched or pushed.
func onGitHub(ctx context.Context, f *Folder) bool {
	n, err := Git(ctx, f.Checkout, "rev-list", "--count", headRefs+f.Branch, "--not", "--glob=refs/remotes/origin/*")
	return err == nil && n == "0"
}
