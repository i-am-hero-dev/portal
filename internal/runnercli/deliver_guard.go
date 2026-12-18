package runnercli

import (
	"context"
	"fmt"
	"strings"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/guardpaths"
)

// maxGuardedShown bounds how many guarded paths the "needs owner push"
// reason names (the reason is stored on the run, max 300 bytes).
const maxGuardedShown = 3

// guardedChanges lists the guarded paths (CI workflows, the recipe, agent
// settings, CODEOWNERS) that any commit of base..branch touches. It looks at
// every commit, not only the final tree: a workflow added and removed again
// still sits in the pushed history. An error is returned as an error, never
// as "nothing found": the push is then refused too (fail closed).
func guardedChanges(ctx context.Context, checkout, base, branch string) ([]string, error) {
	out, err := Git(ctx, checkout, "log", "-m", "--name-only", "--no-renames", "--format=", "-z", base+".."+branch)
	if err != nil {
		return nil, fmt.Errorf("list changed files of %s: %w", branch, err)
	}
	seen := map[string]bool{}
	var hits []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" && !seen[p] && guardpaths.Sensitive(p) {
			seen[p] = true
			hits = append(hits, p)
		}
	}
	return hits, nil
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
		shown := hits
		if len(shown) > maxGuardedShown {
			shown = shown[:maxGuardedShown]
		}
		reason += "the agent changed " + strings.Join(shown, ", ")
		if len(hits) > len(shown) {
			reason += fmt.Sprintf(" and %d more", len(hits)-len(shown))
		}
		reason += " (CI, recipe, agent settings or CODEOWNERS); read the diff and push the branch yourself"
	}
	return &proto.Delivery{Repo: repo, Branch: branch, NeedsPR: trimReason(reason)}
}
