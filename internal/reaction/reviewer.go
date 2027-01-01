package reaction

import (
	"slices"
	"strings"
)

// reviewers are the models a runner can review with, the preferred one first.
// A Codex reviewer is not one of them: a session that runs is asked (Codex).
var reviewers = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2"}

// Authors are the models that did the work. Helpers are models that only its
// subagents used: they may have written a part of it, so they come last.
type Authors struct{ Main, Helpers []string }

// NextReviewer picks the model of the next attempt: never one of the author's
// family (a newer Opus is no second opinion on Opus), never one tried already.
// "" = nobody is left.
func NextReviewer(a Authors, tried []string) string {
	helper := ""
	for _, m := range reviewers {
		switch {
		case slices.Contains(tried, m), hasFamily(a.Main, m):
		case !hasFamily(a.Helpers, m):
			return m
		case helper == "":
			helper = m
		}
	}
	return helper
}

func hasFamily(models []string, m string) bool {
	return slices.ContainsFunc(models, func(o string) bool { return family(o) == family(m) })
}

// family is the name without its version: "claude-opus-5-6" and
// "claude-opus-5-5[1m]" are both "opus". Another vendor's model is its own.
func family(m string) string {
	m = strings.ToLower(m)
	for _, f := range []string{"opus", "sonnet", "haiku", "fable", "mythos"} {
		if strings.Contains(m, f) {
			return f
		}
	}
	return m
}
