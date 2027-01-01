package runnercli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// reviewTools are all that a hosted Claude session gets for a review, beside the
// iamhero tools its token allows.
const reviewTools = "Bash,Read,Grep,Glob"

// fillReview puts the clones and the settled decisions into the folder of a session
// that reviews. What it could not finish it removes.
func (l *Loop) fillReview(ctx context.Context, r *proto.Run, scratch string) error {
	err := l.cloneWhileBeating(context.WithValue(ctx, gitTimeKey{}, cmp.Or(l.copyTime, copyTime)), r, scratch)
	if err == nil {
		err = saveAgreed(r, scratch)
	}
	if err != nil {
		return errors.Join(notFilled(err), os.RemoveAll(scratch))
	}
	return nil
}

// reviewFolder is the folder of a hosted Claude session that reviews a commit: the
// same clones as Codex gets, and the same prompt in a file. The session's first
// message, which comes from the hub, names that file.
func (l *Loop) reviewFolder(ctx context.Context, r *proto.Run) (string, error) {
	if !reviewModel.MatchString(r.ReviewModel) || r.ReviewCommit == "" && r.ReviewReport == "" || len(r.ReviewTasks) == 0 {
		return "", hopeless{fmt.Errorf("bad review: it needs a commit, its task and a Claude model, not %q", clip(r.ReviewModel, 60))}
	}
	if !runIDRe.MatchString(r.ID) {
		return "", hopeless{errors.New("bad review: it needs a run id")}
	}
	// A second try starts anew: the first one left its clones, and changed its run.
	if err := os.RemoveAll(filepath.Join(l.Cfg.DataDir, "runs", r.ID)); err != nil {
		return "", fmt.Errorf("remove what an earlier try left: %w", err)
	}
	asked, own := r, *r
	r = &own
	folders, err := l.workspace().Prepare(ctx, r.ID, r.TaskKey, nil)
	if err != nil {
		return "", err
	}
	if err = l.fillReview(ctx, r, folders.Scratch); err != nil {
		return "", err
	}
	if err = os.WriteFile(filepath.Join(folders.Scratch, model.ReviewPromptFile), []byte(codexPrompt(r)), 0o600); err != nil {
		return "", errors.Join(fmt.Errorf("write what the review asks for: %w", err), os.RemoveAll(folders.Scratch))
	}
	asked.ReviewPast = r.ReviewPast // the hub hears of it when the session starts
	return folders.Scratch, nil
}
