package runnercli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/guardpaths"
)

// maxGuardedShown bounds how many guarded paths the "needs owner push"
// reason names (the reason is stored on the run, max 300 bytes).
const maxGuardedShown = 3

// guarded is what a branch changes that needs the owner.
type guarded struct {
	// blocked are the paths that keep the branch from being pushed: CI workflows,
	// the recipe, agent settings, CODEOWNERS.
	blocked []string
	// held may be pushed, but iamhero does not merge them by itself.
	held []string
	// policy says why the repo's own list of held paths cannot be used.
	policy error
}

// note tells in one line who merges the branch, "" when iamhero does.
func (g *guarded) note() string {
	switch {
	case g.policy != nil:
		return "Only the owner merges it: " + g.policy.Error()
	case len(g.held) > 0:
		// A pull request shows this: as code a name can neither call anybody nor add a line.
		names := make([]string, len(g.held))
		for i, p := range g.held {
			names[i] = "`" + strings.ReplaceAll(strings.Join(strings.Fields(p), " "), "`", "'") + "`"
		}
		if slices.ContainsFunc(g.held, guardpaths.LimitsAgents) {
			return "It needs the permission of the owner, after its review: it changes " + shownPaths(names)
		}
		return "A session merges it after its review, iamhero does not: it changes " + shownPaths(names)
	}
	return ""
}

// shownPaths names the first few paths and counts the rest.
func shownPaths(paths []string) string {
	shown := strings.Join(paths[:min(len(paths), maxGuardedShown)], ", ")
	if more := len(paths) - maxGuardedShown; more > 0 {
		shown += fmt.Sprintf(" and %d more", more)
	}
	return shown
}

// guardedChanges lists the paths of the branch that need the owner, by the shared
// list and the one that base, the default branch, has for the repo. It looks at every commit of
// base..branch, not only the final tree: a workflow added and removed again
// still sits in the pushed history. Of a merge it takes what the merge itself
// changed against the merge git makes of the two sides, so what came in from
// the default branch is not the task's change; and the whole branch is compared
// with the default one as well. It reads the commits in a view of the repo, so
// nothing else the agent wrote there has a say. An error is returned as an
// error, never as "nothing found": the push is then refused too (fail closed).
func guardedChanges(ctx context.Context, checkout, base, branch string) (guarded, error) {
	hits, err := guardedIn(ctx, checkout, base, headRefs+branch)
	if err != nil {
		return guarded{}, fmt.Errorf("list changed files of %s: %w", branch, err)
	}
	return hits, nil
}

func guardedIn(ctx context.Context, checkout, base, ref string) (hits guarded, err error) {
	tip, err := Git(ctx, checkout, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return guarded{}, err
	}
	if base, err = Git(ctx, checkout, "rev-parse", "--verify", base+"^{commit}"); err != nil {
		return guarded{}, err
	}
	view, drop, err := repoView(ctx, checkout)
	if err != nil {
		return guarded{}, err
	}
	defer drop()
	rules, err := policyAt(ctx, view, base)
	if errors.Is(err, prpolicy.ErrUnusable) {
		hits.policy = err
	} else if err != nil {
		return guarded{}, err
	}
	own, names := base+".."+tip, []string{"--name-only", "--no-renames", "--ignore-submodules=none", "--format=", "-z"}
	reads := [][]string{
		append([]string{"log", "--no-merges"}, append(names, own)...),
		append([]string{"log", "--min-parents=3", "-m"}, append(names, own)...),
		{"diff", "--name-only", "--no-renames", "--ignore-submodules=none", "-z", base + "..." + tip},
	}
	merges, err := Git(ctx, view, "rev-list", "--min-parents=2", "--max-parents=2", "--max-count=1", own)
	if err != nil {
		return guarded{}, err
	}
	if merges != "" { // git before 2.36 cannot make a merge again: only then it is refused
		reads = append(reads, append([]string{"log", "--min-parents=2", "--max-parents=2", "--remerge-diff"}, append(names, own)...))
	}
	seen := map[string]bool{}
	for _, args := range reads {
		out, err := Git(ctx, view, args...)
		if err != nil {
			return guarded{}, err
		}
		for _, p := range strings.Split(out, "\x00") {
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			switch guardpaths.Classify(p, rules.OwnerMerges) {
			case guardpaths.Blocked:
				hits.blocked = append(hits.blocked, p)
			case guardpaths.Held:
				hits.held = append(hits.held, p)
			case guardpaths.Free:
			}
		}
	}
	return hits, nil
}

// policyAt reads the repo's rules for pull requests as the commit base has them, never
// as the branch does. No file is the zero policy.
func policyAt(ctx context.Context, view, base string) (prpolicy.Policy, error) {
	have, err := Git(ctx, view, "ls-tree", "--name-only", base, "--", prpolicy.Path)
	if err != nil || have == "" {
		return prpolicy.Policy{}, err
	}
	body, err := Git(ctx, view, "cat-file", "blob", base+":"+prpolicy.Path)
	if err != nil {
		return prpolicy.Policy{}, err
	}
	return prpolicy.Parse([]byte(body))
}

// ownerPushDelivery is the delivery of a branch the runner will not push:
// the agent changed files that decide what CI runs with the repo's secrets
// or what the next agent trusts, and the push would use the owner's own gh
// credentials. The owner reads the diff and pushes (HERO-263).
func ownerPushDelivery(repo, branch string, hits []string, why error) *proto.Delivery {
	reason := "needs owner push — not pushed by the runner: "
	if why != nil {
		reason += "could not check the changed files (" + why.Error() + ")"
	} else {
		reason += "the agent changed " + shownPaths(hits) + " (CI, recipe, agent settings or CODEOWNERS); read the diff and push the branch yourself"
	}
	return &proto.Delivery{Repo: repo, Branch: branch, NeedsPR: trimReason(reason)}
}
