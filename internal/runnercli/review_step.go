package runnercli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// reviewDirName holds one round's diff and findings. It sits in the run's
// workspace next to the repositories (never inside one), so the reviewer's
// file cannot be committed, and it is removed after each round.
const reviewDirName = ".hero-review"

// maxReviewDiff caps the diff handed to the reviewer; a bigger change is
// cut, and the reviewer reads the files themselves.
const maxReviewDiff = 400 << 10

// reviewStep is one review round as a pipeline step: the run line, the step
// trail, then the review itself. A review that could not run (no findings
// file, bad JSON, the reviewer crashed) does not fail the run: the round
// records why, sends nothing back, and the report says so.
func (a *autoRun) reviewStep(ctx context.Context, round int) (ReviewResult, error) {
	a.setStep(fmt.Sprintf("review · round %d of %d", round, maxReviewRounds))
	a.trail.begin("review")
	res, err := a.review(ctx, round)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errRunStopped) {
			a.trail.end(false, "stopped")
			return res, err
		}
		a.log.Warn("review could not run", zap.Int("round", round), zap.Error(err))
		res = ReviewResult{Summary: "The review could not run: " + clip(err.Error(), 300), Failed: true}
		a.trail.end(false, "could not run")
	} else {
		a.trail.end(len(res.Back) == 0, reviewResultText(res))
	}
	a.reviews = append(a.reviews, res)
	return res, nil
}

func reviewResultText(r ReviewResult) string {
	if len(r.Back)+len(r.Nits) == 0 {
		return "no findings"
	}
	return fmt.Sprintf("%d to fix · %d nit(s)", len(r.Back), len(r.Nits))
}

// review prepares the diff, runs a fresh read-only session on it, puts the
// branches back if the reviewer changed them anyway, and reads its findings.
func (a *autoRun) review(ctx context.Context, round int) (ReviewResult, error) {
	workspace := a.f.Scratch
	if len(a.f.Repos) > 0 {
		workspace = filepath.Dir(a.f.Repos[0])
	}
	dir := filepath.Join(workspace, reviewDirName)
	if err := os.RemoveAll(dir); err != nil {
		return ReviewResult{}, fmt.Errorf("clear review folder: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ReviewResult{}, fmt.Errorf("review folder: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			a.log.Warn("remove review folder", zap.Error(err))
		}
	}()
	heads, diff := a.reviewDiff(ctx)
	diffPath := filepath.Join(dir, "diff.patch")
	if err := os.WriteFile(diffPath, diff, 0o600); err != nil {
		return ReviewResult{}, fmt.Errorf("write review diff: %w", err)
	}
	session := newUUID()
	exit, err := a.atLimit.run(ctx, func(goOn string) (int, error) {
		ag, aerr := a.l.agentRun(ctx, a.r, a.ws, a.f, a.ep, session, a.rcs, a.skills, a.secrets, a.ship, "")
		if aerr != nil {
			return -1, aerr
		}
		ag.OnCost = a.trail.addCost // the review step is the running one
		ag.Review, ag.GoOn = reviewPrompt(a.r, workspace, diffPath, filepath.Join(dir, "findings.json"), round), goOn
		done, stop, aerr := a.l.launch(ctx, ag)
		if aerr != nil {
			return -1, fmt.Errorf("start the reviewer: %w", aerr)
		}
		done, away := noteAway(done)
		code := a.l.watch(ctx, done, stop, func() string { return model.RunRunning }, nil, a.report, a.log)
		if ctx.Err() != nil {
			return code, ctx.Err()
		}
		a.restoreHeads(ctx, heads)
		return code, away()
	})
	if err != nil {
		return ReviewResult{}, err
	}
	data, err := readReviewFile(dir)
	if err != nil {
		return ReviewResult{}, fmt.Errorf("reviewer exited %d: %w", exit, err)
	}
	return parseReview(data)
}

// reviewDiff is every repository's diff against its default branch, and
// each worktree's HEAD before the review.
func (a *autoRun) reviewDiff(ctx context.Context) (heads map[string]string, diff []byte) {
	heads = map[string]string{}
	if isCheck(runPipeline(a.r)) {
		for _, dir := range a.f.Repos {
			if h, err := Git(ctx, dir, "rev-parse", "HEAD"); err == nil {
				heads[dir] = h
			}
		}
		return heads, checkDiff(a.r.TaskKey, a.f.Repos)
	}
	var b strings.Builder
	for _, dir := range a.f.Repos {
		if h, err := Git(ctx, dir, "rev-parse", "HEAD"); err == nil {
			heads[dir] = h
		}
		f, err := a.ws.Reg.Find(dir)
		if err != nil {
			continue
		}
		base, err := defaultBranch(ctx, f.Checkout)
		if err != nil {
			continue
		}
		out, err := gitBytes(ctx, dir, maxReviewDiff, "diff", base+"...HEAD")
		if err != nil {
			fmt.Fprintf(&b, "### %s: diff failed (%v); read the files directly\n", f.Repo, err)
			continue
		}
		fmt.Fprintf(&b, "### %s (branch %s against %s)\n%s\n", f.Repo, f.Branch, base, out)
	}
	if b.Len() == 0 {
		b.WriteString("No repository diff: the result is in the run's files.\n")
	}
	return heads, []byte(b.String())
}

// restoreHeads undoes anything a reviewer changed despite the rules: a new
// commit is reset away, edits to tracked files are dropped. The agent's own
// work is the HEAD recorded before the review, so nothing of it is lost.
func (a *autoRun) restoreHeads(ctx context.Context, heads map[string]string) {
	for dir, head := range heads {
		now, err := Git(ctx, dir, "rev-parse", "HEAD")
		dirty, serr := Git(ctx, dir, "status", "--porcelain", "--untracked-files=no")
		if err == nil && now == head && serr == nil && dirty == "" {
			continue
		}
		a.log.Warn("the reviewer changed the branch: putting it back", zap.String("repo", dir))
		if _, err := Git(ctx, dir, "reset", "--hard", head); err != nil {
			a.log.Error("restore the branch after review", zap.String("repo", dir), zap.Error(err))
		}
	}
}

// readReviewFile reads the reviewer's file through an os.Root of the review
// folder, so a symlink planted there cannot point the runner at a host file.
func readReviewFile(dir string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open review folder: %w", err)
	}
	defer root.Close() //nolint:errcheck // read-only
	data, err := readHead(root, "findings.json", maxReviewFileSize+1)
	if err != nil {
		return nil, fmt.Errorf("the reviewer wrote no findings file: %w", err)
	}
	if len(data) > maxReviewFileSize {
		return nil, errors.New("the findings file is too big")
	}
	return data, nil
}

// sendReview attaches the review rounds to the task as review.md, so the
// owner sees what the reviewer found and what is still open at hand-over.
func (a *autoRun) sendReview(ctx context.Context, open []ReviewFinding) {
	if len(a.reviews) == 0 {
		return
	}
	hub, ok := a.l.Hub.(Uploader)
	if !ok {
		return
	}
	if err := hub.AttachFile(ctx, a.r.ID, "review.md", []byte(reviewReport(runPipeline(a.r), a.reviews, open))); err != nil {
		a.log.Warn("review report not attached", zap.Error(err))
	}
}
