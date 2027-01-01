package runnercli

import (
	"context"
	"strconv"
	"strings"
)

// ownCommits counts the commits of tip that none of the refs in past has. A
// merge that is just what git makes of its two sides is no work of anybody: the
// runner makes one in every round, and it is not counted.
func ownCommits(ctx context.Context, dir, tip string, past ...string) (int, error) {
	args := make([]string, 0, 1+len(past))
	args = append(args, tip)
	for _, ref := range past {
		args = append(args, "^"+ref)
	}
	out, err := Git(ctx, dir, append([]string{"rev-list", "--count"}, args...)...)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(out)
	if err != nil {
		return 0, err
	}
	merges, err := Git(ctx, dir, append([]string{"rev-list", "--min-parents=2", "--max-parents=2"}, args...)...)
	if err != nil {
		return 0, err
	}
	if merges == "" {
		return n, nil
	}
	view, drop, err := repoView(ctx, dir)
	if err != nil {
		return 0, err
	}
	defer drop()
	for _, sha := range strings.Fields(merges) {
		if plainMerge(ctx, view, sha) {
			n--
		}
	}
	return n, nil
}

// plainMerge reports whether git makes the same tree of the two parents again.
// With a conflict, or when it cannot tell, the merge counts as work.
func plainMerge(ctx context.Context, dir, sha string) bool {
	made, err := Git(ctx, dir, "merge-tree", "--write-tree", "--no-messages", sha+"^1", sha+"^2")
	if err != nil {
		return false
	}
	has, err := Git(ctx, dir, "rev-parse", "--verify", sha+"^{tree}")
	return err == nil && has == made
}
