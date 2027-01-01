// Package guardpaths lists the repo paths an agent must not change on its own: CI
// workflows, the project's own agent recipe, the agent settings, the git hooks and
// the code-owner rules. There are two answers for a path:
//
//   - NoPush: the runner does not even push a branch that touches it, because CI
//     may run it with the repo's secrets, or the next agent trusts it, before
//     anybody looked.
//   - OwnerMerges: a pull request may change it, but iamhero does not merge that by
//     itself. Every path of NoPush is one of these, and a project can add its own.
//     With an ok and green checks a session merges it. Only what limits the agents
//     themselves (LimitsAgents) needs the permission of the owner.
//
// The runner and the auto-merge gate both read this package, so they cannot drift
// apart.
package guardpaths

import (
	"path"
	"slices"
	"strings"
)

// noPushDirs are directories whose whole content is guarded. Matching is by path
// prefix at the repo root, case-insensitively (git hosts differ in case rules).
var noPushDirs = []string{".github/", ".iamhero/", ".claude/"}

// agentTexts are the parts of .claude/ that only tell an agent how to work. An
// agent may push them, and they are merged like any other file. Only what is inside
// counts: a file or a link in the place of the folder itself is guarded.
var agentTexts = []string{".claude/skills/", ".claude/commands/", ".claude/agents/"}

// ownerDirs and ownerFiles may be pushed, but iamhero does not merge them: the hooks,
// the rules that every commit is checked by, and the settings of other agent clients.
// mcpFile is one of those in any folder.
var (
	ownerDirs  = []string{".githooks/", ".husky/", ".codex/", ".cursor/", ".gemini/"}
	ownerFiles = []string{".git-dod.conf"}
)

const mcpFile = ".mcp.json"

// codeOwners is guarded wherever it sits in the tree (the root, docs/ or .github/).
const codeOwners = "codeowners"

// clean brings a path from git or GitHub to one form: "./.github/x" and
// ".github//x" must not slip by, and neither may a quoted git name.
func clean(p string) string {
	p = strings.ToLower(strings.TrimSpace(strings.Trim(p, `"`)))
	return strings.TrimPrefix(path.Clean("/"+p), "/")
}

func inside(p string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(d string) bool { return strings.HasPrefix(p, d) })
}

// NoPush reports whether the runner refuses to push a change of the path.
func NoPush(p string) bool {
	p = clean(p)
	if path.Base(p) == codeOwners {
		return true
	}
	return inside(p+"/", noPushDirs) && !inside(p, agentTexts)
}

// AgentText reports whether the path tells an agent how to work (skills, commands,
// agent descriptions). It is merged without the owner, but only with an ok of Codex.
func AgentText(p string) bool { return inside(clean(p), agentTexts) }

// Class is what iamhero does by itself with a change of a path.
type Class int

const (
	// Free: it is pushed and merged like any other.
	Free Class = iota
	// Held: it is pushed, and iamhero does not merge it by itself.
	Held
	// Blocked: the runner does not even push it.
	Blocked
)

// Classify is the one answer that the runner and the auto-merge gate both go by. own
// is the project's own list from its default branch, already checked by CheckPattern.
func Classify(p string, own []string) Class {
	if NoPush(p) {
		return Blocked
	}
	p = clean(p)
	if inside(p+"/", ownerDirs) || slices.Contains(ownerFiles, p) || path.Base(p) == mcpFile ||
		slices.ContainsFunc(own, func(pattern string) bool { return matches(pattern, p) }) {
		return Held
	}
	return Free
}

// limitDirs, limitFiles and limitWords tell what limits agents: the settings of the known
// clients, the project's recipe and merge rules, and everything about hooks, about the
// check of commits in CI or about what may leave the machine, whatever folder it is in.
var (
	limitDirs  = []string{".iamhero/", ".claude/", ".codex/", ".cursor/", ".gemini/"}
	limitFiles = []string{codeOwners, mcpFile}
	limitWords = []string{"hook", "husky", "egress", "verify-commits"}
)

// LimitsAgents reports whether a path that is held also says what agents may do. The rules
// for commits and the code owners count too.
func LimitsAgents(p string) bool {
	p = clean(p)
	return slices.Contains(limitFiles, path.Base(p)) || slices.Contains(ownerFiles, p) ||
		slices.ContainsFunc(limitWords, func(w string) bool { return strings.Contains(p, w) }) ||
		inside(p+"/", limitDirs) && !inside(p, agentTexts)
}

// OwnerMerges reports whether iamhero leaves the merge of a change of the path to others.
func OwnerMerges(p string, own []string) bool { return Classify(p, own) != Free }

// FilterOwner returns the paths whose merge iamhero leaves to others, in order.
func FilterOwner(paths, own []string) []string {
	var out []string
	for _, p := range paths {
		if OwnerMerges(p, own) {
			out = append(out, p)
		}
	}
	return out
}
