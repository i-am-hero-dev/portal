package automerge

import (
	"context"

	taskmodel "iamhero.dev/internal/task/model"
)

// Merges reads whether a commit is a merge of the default branch.
type Merges interface {
	// MergedFrom is the first parent of such a merge that the default branch does not have,
	// "" for every other commit. agentText: what first changes may hold what only Codex approves.
	MergedFrom(ctx context.Context, tenantID, repo, sha string) (first string, agentText bool, err error)
}

// MergeNote says where the review of a merge of main on top of an ok starts. The review
// counts like any other: nothing is stored and no gate reads this.
type MergeNote struct {
	Merges Merges
	OK     interface {
		Qualifies(ctx context.Context, t *taskmodel.Task, repo, sha string, codexOnly bool) (bool, error)
	}
}

// Of is the note for a review of sha, "" when sha is no merge of main into an approved commit.
func (n *MergeNote) Of(ctx context.Context, t *taskmodel.Task, repo, sha string) (string, error) {
	first, agentText, err := n.Merges.MergedFrom(ctx, t.TenantID, repo, sha)
	if err != nil || first == "" {
		return "", err
	}
	ok, err := n.OK.Qualifies(ctx, t, repo, first, agentText)
	if err != nil || !ok {
		return "", err
	}
	return first + " has an ok, and " + sha + " merges the default branch into it. Start with what the merge itself changed: git show --remerge-diff " + sha +
		" (where it resolved a conflict, the diff may be quoted with the task data; when it shows nothing, git resolved it alone)." +
		" That command writes for git: when the sandbox stops it, read the merge against both sides, which writes nothing and also shows a side taken whole:" +
		" git diff " + sha + "^1 " + sha + " and git diff " + sha + "^2 " + sha + ", first for the files that are in both git diff --name-only " + sha + "^1..." + sha + "^2 and " + sha + "^2..." + sha + "^1." +
		" Read further as far as those changes reach. Your verdict is of the whole commit, like any other.", nil
}
