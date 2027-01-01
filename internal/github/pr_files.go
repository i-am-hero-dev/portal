package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/reponame"
)

const (
	// MaxPRFiles is how many changed files are listed; a PR with more is blocked by
	// the auto-merge gate rather than judged on a part of its files.
	MaxPRFiles  = automerge.MaxPRFiles
	prFilesPage = 100
	// prFilesMaxBytes bounds one page: GitHub sends the patch of every file along.
	prFilesMaxBytes = 32 << 20
	// prReads is how often a PR that changes under the reader is read again.
	prReads = 3
)

// PRFile is one changed file of a pull request.
type PRFile struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"` // set on a rename
}

// prFiles are the changed files of a pull request.
type prFiles struct {
	// names has both names of a rename: moving a file out of .github/ is as
	// sensitive as editing it.
	names []string
	// records is how many files GitHub listed, a rename once. Callers that must
	// know the list is whole compare it with the PR's changed_files.
	records int
}

var errPRMoves = errors.New("github: the pull request changed while its files were read")

// prWithFiles reads a pull request and all its changed files as one state: when a
// push or a new base came between the calls, what was read is thrown away and read
// again. An abandoned pull request and one over MaxPRFiles come without files. A
// merged one has them: the tier of a task is judged over all its pull requests.
func (a *AppClient) prWithFiles(ctx context.Context, token, owner, name string, number int) (*PRInfo, prFiles, error) {
	pr, err := a.GetPR(ctx, token, owner, name, number)
	if err != nil {
		return nil, prFiles{}, err
	}
	for range prReads {
		if (pr.State != "open" && !pr.Merged) || pr.ChangedFiles == 0 || pr.ChangedFiles > MaxPRFiles {
			return pr, prFiles{}, nil
		}
		files, err := a.listPRFiles(ctx, token, owner, name, number)
		if err != nil {
			return nil, prFiles{}, err
		}
		now, err := a.GetPR(ctx, token, owner, name, number)
		if err != nil {
			return nil, prFiles{}, err
		}
		if pr.sameDiff(now) {
			return now, files, nil
		}
		pr = now
	}
	return nil, prFiles{}, errPRMoves
}

// sameDiff: both reads show the same commits against the same branch of the same repo.
func (p *PRInfo) sameDiff(now *PRInfo) bool {
	return p.Head == now.Head && p.Base == now.Base && p.ChangedFiles == now.ChangedFiles
}

// listPRFiles reads every page up to MaxPRFiles. A file that two pages name counts
// once, so it cannot make up for one that slipped between them.
func (a *AppClient) listPRFiles(ctx context.Context, token, owner, name string, number int) (prFiles, error) {
	if !reponame.ValidPart(owner) || !reponame.ValidPart(name) || number <= 0 {
		return prFiles{}, errx.Validation("bad repo or pull request number")
	}
	var out prFiles
	seen := map[string]bool{}
	for page := 1; page <= MaxPRFiles/prFilesPage; page++ {
		var got []PRFile
		path := fmt.Sprintf("/repos/%s/%s/pulls/%d/files?per_page=%d&page=%d", owner, name, number, prFilesPage, page)
		if _, err := a.callUpTo(ctx, prFilesMaxBytes, http.MethodGet, path, "token "+token, nil, &got); err != nil {
			return prFiles{}, err
		}
		for _, f := range got {
			if seen[f.Filename] {
				continue
			}
			seen[f.Filename] = true
			out.records++
			out.names = append(out.names, f.Filename)
			if f.PreviousFilename != "" {
				out.names = append(out.names, f.PreviousFilename)
			}
		}
		if len(got) < prFilesPage {
			break
		}
	}
	return out, nil
}

// pullRequestRules reads prpolicy.Path at the head of the repo's default branch,
// never at a branch that a caller names. No file is the zero policy.
func (a *AppClient) pullRequestRules(ctx context.Context, token, owner, name string) (prpolicy.Policy, error) {
	body, found, err := a.ruleFile(ctx, token, owner, name, prpolicy.Path)
	if errors.Is(err, errNotPlain) {
		return prpolicy.Policy{}, fmt.Errorf("%w: %w", prpolicy.ErrUnusable, err)
	}
	if err != nil || !found {
		return prpolicy.Policy{}, err
	}
	return prpolicy.Parse(body)
}

// ciRules reads prpolicy.CIPath the same way. No file is the zero value.
func (a *AppClient) ciRules(ctx context.Context, token, owner, name string) (prpolicy.CI, error) {
	body, found, err := a.ruleFile(ctx, token, owner, name, prpolicy.CIPath)
	if errors.Is(err, errNotPlain) {
		return prpolicy.CI{}, &prpolicy.CIError{Why: err}
	}
	if err != nil || !found {
		return prpolicy.CI{}, err
	}
	return prpolicy.ParseCI(body)
}

// ruleFile reads a file at the head of the default branch. An empty repo has none.
func (a *AppClient) ruleFile(ctx context.Context, token, owner, name, path string) (body []byte, found bool, err error) {
	sha, err := a.DefaultBranchHead(ctx, token, owner, name)
	if errors.Is(err, errEmptyRepo) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return a.ReadFile(ctx, token, owner, name, path, sha)
}
