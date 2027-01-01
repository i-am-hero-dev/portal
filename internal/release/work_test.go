package release

import (
	"testing"

	"iamhero.dev/internal/release/model"
)

// A pull request of hero/DEMO-2 carries a commit w of DEMO-1. DEMO-1's reviewer read w, its
// own last commit there, not the head h. Its ok at w holds nothing back, whether the pull
// request was squashed into m (whose title names both) or merged with its commits.
func TestJudge_AnOkAtTheTaskOwnCommitInAnotherPullRequest(t *testing.T) {
	commit := func(s string, keys []string, parents ...string) model.Commit {
		return model.Commit{SHA: sha(s), Title: s, Parents: parents, ChecksRead: true, Checks: green(), Keys: keys}
	}
	squash := commit("m", []string{"DEMO-2", "DEMO-1"}, sha("0"))
	merged := []model.Commit{commit("w", []string{"DEMO-1"}, sha("0")), commit("h", []string{"DEMO-2"}, sha("w")), commit("m", nil, sha("0"), sha("h"))}
	for name, commits := range map[string][]model.Commit{"squashed": {squash}, "merged": merged} {
		t.Run(name, func(t *testing.T) {
			commits[len(commits)-1].OnBranch = true
			l := &model.Line{Production: sha("0"), Base: sha("0"), Branch: "main", Heads: []string{sha("m")}, Total: len(commits), Head: sha("m"), Commits: commits}
			f := facts(l, Verdict{TaskKey: "DEMO-2", SHA: sha("h"), OK: true, At: at(1)}, Verdict{TaskKey: "DEMO-1", SHA: sha("w"), OK: true, At: at(2)})
			f.Merges = []Merge{
				{TaskKey: "DEMO-2", SHA: sha("m"), Head: sha("h"), Commits: []string{sha("w")}, Own: true},
				{TaskKey: "DEMO-1", SHA: sha("m"), Head: sha("h"), Commits: []string{sha("w")}},
			}
			want(t, Judge(f), "m", "", "")
		})
	}
}
