package taskpr

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
)

const (
	// readTime bounds what a hand-over waits for GitHub.
	readTime = 10 * time.Second
	// reads is how often GitHub is asked for the same thing when it fails.
	reads = 3
)

// readPause is the time between two of these reads; tests shorten it.
var readPause = 500 * time.Millisecond

// live is a pull request that hands the task over: open or merged, from the branch of
// the task into the default branch.
type live struct {
	repo   string
	number int
	Pull
}

// pulls is what GitHub says about the pull requests on record.
type pulls struct {
	live []live
	// open names one that is open, wherever it goes.
	open string
	// astray says why an open or merged one does not hand the task over.
	astray string
	// unread is why one could not be read.
	unread error
}

// CheckHandOver refuses a report that hands the task over without its pull request.
// It asks only in a project with a repo that requires one (prpolicy). What GitHub does
// not answer is not taken for a yes: when the hand-over depends on it the report is
// refused, nothing is stored and the caller tries again.
func (s *Service) CheckHandOver(ctx context.Context, t *taskmodel.Task, r *taskmodel.Report) error {
	repos, err := s.Repos(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	github, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	required, others, err := s.requiring(github, t, repos)
	if err != nil || len(required) == 0 {
		return err
	}
	if r.NoCode && len(r.Commits) > 0 {
		return errx.Validation("no_code says that the work has no code, but the report lists commits: leave one of them out")
	}
	known, err := s.recorded(ctx, t)
	if err != nil {
		return err
	}
	found := s.pullsOf(github, t, known, required)
	if r.NoCode {
		if found.open != "" {
			return errx.Validation("no_code says that the work has no code, but " + found.open + " is open: leave no_code out, or close the pull request")
		}
		return found.unread
	}
	missing, err := s.missing(github, t, found.live, others, r.Commits)
	switch {
	case err != nil:
		return err
	case missing == "" && len(found.live)+len(r.Commits) > 0:
		return nil // every commit is in a pull request, or in a repo that asks for none
	case found.unread != nil:
		return found.unread
	case found.astray != "":
		return errx.Validation(found.astray)
	case len(found.live) == 0:
		return errx.Validation(fmt.Sprintf("%s is handed over with a pull request (%s): push the branch %s, call open_pr, then report again. Work without code: report with no_code true", t.Key, strings.Join(required, ", "), taskkey.Branch(t.Key)))
	}
	return errx.Validation(fmt.Sprintf("commit %s is not in PR #%d of %s: push it to the branch, or name the commits as they are there. One of a repo that iamhero cannot read goes into done, not into commits", missing, found.live[0].number, found.live[0].repo))
}

// CheckMoveToReview implements task.HandOverGate: in a project with a repo that requires a
// pull request the task goes to review only with a report, because CheckHandOver looks at it.
// Like there, what GitHub does not answer is no yes. A page asks nobody outside while it is
// drawn, so there any repo may be one that requires it.
func (s *Service) CheckMoveToReview(ctx context.Context, t *taskmodel.Task, page bool) error {
	repos, err := s.Repos(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	required := repos
	if !page {
		github, cancel := context.WithTimeout(ctx, readTime)
		defer cancel()
		if required, _, err = s.requiring(github, t, repos); err != nil {
			return err
		}
	}
	if len(required) == 0 {
		return nil
	}
	return errx.Validation(fmt.Sprintf("%s may need a pull request (%s): hand it over with report_progress and state ready_for_review, which looks for it and moves the task to review. A done task is opened again by a person first, or its new work gets a task of its own", t.Key, strings.Join(required, ", ")))
}

// pullsOf asks GitHub about the pull requests on record in the repos, the newest first.
func (s *Service) pullsOf(ctx context.Context, t *taskmodel.Task, all []automerge.RunPR, repos []string) (out pulls) {
	slices.Reverse(all)
	for i := range all {
		repo, n := all[i].Repo, all[i].Number
		if !slices.Contains(repos, repo) || slices.ContainsFunc(all[:i], func(p automerge.RunPR) bool { return p.Repo == repo && p.Number == n }) {
			continue
		}
		name := fmt.Sprintf("PR #%d of %s", n, repo)
		pull, err := again(ctx, func() (Pull, error) { return s.GitHub.Pull(ctx, tenant.MustGet(ctx), repo, n) })
		if err != nil {
			out.unread = s.notRead(ctx, name, err)
			continue
		}
		if !pull.Open && !pull.Merged {
			continue
		}
		if pull.Open && out.open == "" {
			out.open = name
		}
		if strings.EqualFold(pull.HeadRepo, pull.BaseRepo) && pull.BaseRepo != "" && !strings.EqualFold(pull.BaseRepo, repo) {
			if out.astray == "" {
				out.astray = fmt.Sprintf("%s is in %s now: the repo has another name on GitHub, and iamhero does not merge under the old one. Have the owner put %s in place of %s in the project, call open_pr with it, then report again",
					name, pull.BaseRepo, pull.BaseRepo, repo)
			}
			continue
		}
		if branch := taskkey.Branch(t.Key); pull.HeadRef != branch || !strings.EqualFold(pull.HeadRepo, repo) || !strings.EqualFold(pull.BaseRepo, repo) || pull.DefaultBranch == "" || pull.Base != pull.DefaultBranch {
			if out.astray == "" {
				out.astray = fmt.Sprintf("%s goes from %s of %s into %s, and the task is handed over with one from %s of %s into %s: change its base on GitHub, or close it and call open_pr, then report again",
					name, pull.HeadRef, pull.HeadRepo, pull.Base, branch, repo, pull.DefaultBranch)
			}
			continue
		}
		out.live = append(out.live, live{repo, n, pull})
	}
	return out
}

// missing returns the first commit that is in none of the pull requests and in none of
// the other repos, which ask for no pull request: it was not pushed, or a forced push
// replaced it. Without a pull request a commit of another repo counts only when it is
// newer than the task, or any old one would do for work that nobody pushed.
func (s *Service) missing(ctx context.Context, t *taskmodel.Task, found []live, others []string, commits []taskmodel.CommitRef) (string, error) {
	var since time.Time
	if len(found) == 0 {
		since = t.CreatedAt
	}
	for _, c := range commits {
		known, err := s.known(ctx, found, others, since, strings.ToLower(strings.TrimSpace(c.SHA)))
		if err != nil {
			return "", s.notRead(ctx, "commit "+c.SHA, err)
		}
		if !known {
			return c.SHA, nil
		}
	}
	return "", nil
}

func (s *Service) known(ctx context.Context, found []live, others []string, since time.Time, sha string) (bool, error) {
	if len(sha) < 7 {
		return false, nil // no id: it would fit too many
	}
	for i := range found {
		if slices.ContainsFunc(found[i].Commits, func(full string) bool { return strings.HasPrefix(full, sha) }) {
			return true, nil
		}
	}
	for i := range found {
		p := &found[i]
		if p.All {
			continue
		}
		if in, err := again(ctx, func() (bool, error) { return s.GitHub.Holds(ctx, tenant.MustGet(ctx), p.repo, &p.Pull, sha) }); in || err != nil {
			return in, err
		}
	}
	for _, repo := range others {
		made, err := again(ctx, func() (time.Time, error) { return s.GitHub.Made(ctx, tenant.MustGet(ctx), repo, sha) })
		if err != nil {
			return false, err
		}
		if !made.IsZero() && !made.Before(since) {
			return true, nil
		}
	}
	return false, nil
}

// notRead is the answer when the hand-over depends on something GitHub did not tell.
func (s *Service) notRead(ctx context.Context, what string, err error) error {
	logctx.L(ctx, s.Log).Warn("hand-over: GitHub is not read", zap.String("what", what), zap.Error(err))
	return errx.Conflict(what + " could not be read from GitHub. Nothing is saved: report again in a minute")
}

// again reads up to reads times. A file that cannot be used stays so, and so does
// an access that is missing.
func again[T any](ctx context.Context, read func() (T, error)) (out T, err error) {
	for i := range reads {
		if i > 0 {
			select {
			case <-ctx.Done():
				return out, err
			case <-time.After(readPause):
			}
		}
		if out, err = read(); err == nil || errors.Is(err, prpolicy.ErrUnusable) || errors.Is(err, ErrNoPermission) || errors.Is(err, ErrNotConnected) {
			return out, err
		}
	}
	return out, err
}
