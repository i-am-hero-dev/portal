package runnercli

import (
	"iamhero.dev/internal/runner/proto"
)

// works runs a session that commits file and ends well.
func (e *copyEnv) works(file string) (sha string) {
	e.t.Helper()
	r, folder := e.starts("DEMO-1")
	id := e.session(r, folder)
	sha = e.commit(folder, file)
	e.ends(r, id, true)
	return sha
}

// squash merges hero/DEMO-1 into a branch on GitHub as one new commit, and the
// hub hears of it. It returns that commit.
func (e *copyEnv) squash(into string) string {
	e.t.Helper()
	run(e.t, e.other, "fetch", "-q", "origin")
	run(e.t, e.other, "checkout", "-q", "-B", into, "origin/main")
	run(e.t, e.other, "-c", "user.email=o@x", "-c", "user.name=o", "merge", "-q", "--squash", "origin/hero/DEMO-1")
	run(e.t, e.other, "-c", "user.email=o@x", "-c", "user.name=o", "commit", "-q", "-m", "squashed")
	run(e.t, e.other, "push", "-q", "origin", into)
	commit := run(e.t, e.other, "rev-parse", "HEAD")
	e.merged = append(e.merged, proto.MergedBranch{Repo: "alice/portal", Branch: "hero/DEMO-1", Head: e.onGitHub("hero/DEMO-1"), Commit: commit})
	return commit
}
