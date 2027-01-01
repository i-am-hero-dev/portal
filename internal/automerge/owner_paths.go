package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/guardpaths"
)

// pullRequest reads the pull request and, while it is open, what the default
// branch of its repo says about the paths that iamhero does not merge by itself. A rules file
// that cannot be used is a verdict (RulesProblem); one that cannot be read now is
// an error, and the look is made again.
func pullRequest(ctx context.Context, repo Repo, number int) (PRState, error) {
	pr, err := repo.PullRequest(ctx, number)
	if err != nil || !pr.Open {
		return pr, err
	}
	rules, err := repo.Rules(ctx)
	if errors.Is(err, prpolicy.ErrUnusable) {
		pr.RulesProblem = err.Error()
		return pr, nil
	}
	pr.OwnerMerges, pr.CI = rules.OwnerMerges, rules.CI
	return pr, err
}

// ownerMerges is why the pull request needs the owner: it changes what limits the
// agents, or nobody can tell what it changes. "" when it does not.
func (p *PRState) ownerMerges() string {
	if p.RulesProblem != "" {
		return model.OwnerMergesWait + ": " + p.RulesProblem
	}
	var hits []string
	for _, f := range guardpaths.FilterOwner(p.Files, p.OwnerMerges) {
		if guardpaths.LimitsAgents(f) {
			hits = append(hits, f)
		}
	}
	if len(hits) == 0 {
		return ""
	}
	return model.OwnerMergesWait + ": it changes " + strings.Join(firstN(hits, 3), ", ") + ", which limits what agents may do (hooks, agent settings, merge rules or CODEOWNERS)"
}

// sessionMerges is why iamhero leaves the merge to a session, "" when it does not.
func (p *PRState) sessionMerges() string {
	hits := guardpaths.FilterOwner(p.Files, p.OwnerMerges)
	if len(hits) == 0 {
		return ""
	}
	return "it changes " + strings.Join(firstN(hits, 3), ", ") + " (CI, deploy or the repo's own list)"
}

// toOthers turns a merge that every rule allows, the review too, into the word that the
// owner has to permit it or that a session does it. A hold wins, and so does a verdict that
// came while this look judged: both would have stopped the merge of iamhero.
func (a *Activity) toOthers(ctx context.Context, d Decision, rec *model.Delivery, in Input) (Decision, error) {
	if d.Action != ActionMerge || d.Owner == "" && d.Session == "" {
		return d, nil
	}
	if pr := rec.FindPR(in.Repo, in.PR); pr != nil && pr.Hold() != nil {
		return Decision{Action: ActionBlock, Reason: truncate(model.HoldPrefix + pr.Hold().Reason)}, nil
	}
	now, err := a.Reviews.Version(ctx, rec.TaskID)
	if err != nil {
		return d, fmt.Errorf("read the reviews once more: %w", err)
	}
	if now != d.reviews {
		return Decision{Action: ActionWait, Reason: verdictWait}, nil
	}
	if d.Owner != "" {
		return Decision{Action: ActionBlock, Reason: d.Owner}, nil
	}
	return Decision{Action: ActionBlock, Reason: model.SessionMerges + ": " + d.Session}, nil
}

// verdictWait: the head is judged again with the verdict that just came.
const verdictWait = "a verdict came just before the merge"
