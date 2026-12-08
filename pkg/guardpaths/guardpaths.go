// Package guardpaths lists the repo paths an agent must not change on its
// own (HERO-263): CI workflows, the project's own agent recipe, the agent
// settings and the code-owner rules. A commit that touches them is pushed by
// the owner, never by the runner with the owner's credentials, and a PR that
// touches them is never auto-merged. Both the runner and the auto-merge gate
// read this one list so they cannot drift apart.
package guardpaths

import (
	"path"
	"strings"
)

// dirs are directories whose whole content is guarded. Matching is by path
// prefix at the repo root, case-insensitively (git hosts differ in case rules).
var dirs = []string{".github/", ".iamhero/", ".claude/"}

// files are guarded wherever they sit in the tree (CODEOWNERS may live in
// the root, docs/ or .github/).
var files = []string{"codeowners"}

// Sensitive reports whether a repo-relative path is guarded. The path comes
// from git or GitHub, so it is cleaned first: "./.github/x" and
// ".github//x" must not slip by, and neither may a quoted git name.
func Sensitive(p string) bool {
	p = strings.ToLower(strings.TrimSpace(strings.Trim(p, `"`)))
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	for _, d := range dirs {
		if strings.HasPrefix(p+"/", d) {
			return true
		}
	}
	base := path.Base(p)
	for _, f := range files {
		if base == f {
			return true
		}
	}
	return false
}

// Filter returns the guarded paths of paths, in order.
func Filter(paths []string) []string {
	var out []string
	for _, p := range paths {
		if Sensitive(p) {
			out = append(out, p)
		}
	}
	return out
}
