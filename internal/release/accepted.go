package release

import (
	"slices"

	"iamhero.dev/internal/release/model"
)

// withAccepted are the verdicts and what the owner accepted on a task's page. Such
// an approval is judged as an ok of that task at the commit: it also speaks for the
// task's earlier commits and answers the reviews that sent the task back, later ones
// too, see stands. Unlike such an ok, it says nothing about the merge
// of a pull request whose last commit it names: that is built on work of other
// branches, which the owner was not asked about. Any other approval is about its own commit only.
func withAccepted(verdicts []Verdict, marks []model.Mark) []Verdict {
	out := verdicts
	for i := range marks {
		m := &marks[i]
		if m.Kind != model.KindApproval || m.TaskKey == "" || !m.Open() {
			continue
		}
		// Codex: an earlier commit without a task that was sent back on this task is
		// accepted with its fix, as such a session's ok does.
		out = append(slices.Clip(out), Verdict{TaskKey: m.TaskKey, SHA: m.SHA, OK: true, Codex: true, Owner: true, Stands: !m.OfAgent(), At: m.At})
	}
	return out
}
