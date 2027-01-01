package release

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// A task that was sent back does not hold the deploy for a commit that changes
// only the runner, whichever commit the review named; it holds its commit of the hub.
func TestJudge_ACommitThatTheDeployDoesNotShip(t *testing.T) {
	list := []model.DeployPath{{Part: "runner", Path: "internal/cli/"}}
	for files, held := range map[string]bool{"internal/cli/a.go": false, "internal/cli/a.go,docs/a.md": false, "internal/shop/a.go": true, "internal/cli/a.go,internal/shop/a.go": true} {
		t.Run(files, func(t *testing.T) {
			changed := strings.Split(files, ",")
			l := line("bcd")
			c := &l.Commits[1]
			c.Keys, c.FilesRead, c.CodeRead, c.HasCode = []string{"DEMO-T"}, true, true, model.HasCode(changed)
			c.NotInDeploy = model.NotInDeploy(changed, list)
			b, d := verdict("b", true, 1), verdict("d", true, 1)
			back := Verdict{TaskKey: "DEMO-T", SHA: sha("c"), At: at(2)}

			for name, f := range map[string]*Facts{"sent back": facts(l, b, d, back), "not reviewed": facts(l, b, d)} {
				a, all := Decide(f)
				if held {
					assert.Equal(t, "c", a.Blocked.Commit.SHA[:1], name)
					assert.Equal(t, "b", a.Candidate.SHA[:1], name)
					continue
				}
				want(t, a, "d", "", "")
				assert.Nil(t, all[1].Block, name)
			}

			f := facts(l, b, d)
			f.Marks = []model.Mark{{Kind: model.KindHold, SHA: sha("c"), Reason: "wait", At: at(3)}}
			want(t, Judge(f), "b", "c", ReasonHold)
		})
	}
}

// The refused commit of the runner is let by, the code of the same task in the hub
// waits for the fix.
func TestJudge_ABackAtTheRunnerHoldsTheHubPartOfTheTask(t *testing.T) {
	l := line("bcd")
	l.Commits[1].Keys, l.Commits[1].NotInDeploy, l.Commits[1].HasCode = []string{"DEMO-T"}, "runner", true
	l.Commits[2].Keys, l.Commits[2].HasCode = []string{"DEMO-T"}, true
	a, all := Decide(facts(l, verdict("b", true, 1), Verdict{TaskKey: "DEMO-T", SHA: sha("c"), At: at(2)}))
	want(t, a, "c", "d", ReasonBack)
	require.Nil(t, all[1].Block)
}

// An ok at a commit of the runner that names no task is about that one only: it does
// not let earlier work of the reviewed task ship.
func TestJudge_AnOkAtARunnerCommitWithoutATask(t *testing.T) {
	for _, okay := range []bool{true, false} {
		l := line("bcd")
		l.Commits[0].Keys, l.Commits[0].HasCode = []string{"DEMO-T"}, true
		l.Commits[1].Keys, l.Commits[1].NotInDeploy, l.Commits[1].HasCode = nil, "runner", true
		first := codex(Verdict{TaskKey: "DEMO-T", SHA: sha("c"), OK: okay, At: at(2)})
		want(t, Judge(facts(l, verdict("d", true, 1), first)), "", "b", map[bool]Reason{true: ReasonNoReview, false: ReasonBack}[okay])
		l.Commits[0].Keys = []string{"DEMO-B"}
		want(t, Judge(facts(l, verdict("b", true, 1), verdict("d", true, 1), first)), "d", "", "")
		f := facts(l, verdict("b", true, 1), verdict("d", true, 1), codex(Verdict{TaskKey: "DEMO-T", SHA: sha("c"), At: at(2)}), codex(Verdict{TaskKey: "DEMO-T", SHA: sha("c"), OK: true, At: at(3)}))
		want(t, Judge(f), "d", "", "")
	}
}
