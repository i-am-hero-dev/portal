package release

import (
	"fmt"
	"testing"
	"time"

	"iamhero.dev/internal/release/model"
)

// BenchmarkJudge is what a view of the release costs without the database: a
// usual line, and one near model.MaxCommits, each commit with a pull request that
// has four oks of Codex.
func BenchmarkJudge(b *testing.B) {
	for _, n := range []int{44, 400} {
		f := &Facts{Line: &model.Line{Production: "p", Base: "p", Total: n}}
		for i := range n {
			c := model.Commit{SHA: fmt.Sprintf("%040x", i+1<<20), Keys: []string{fmt.Sprintf("DEMO-%d", i)}, OnBranch: true, HasCode: true, CodeRead: true}
			if i > 0 {
				c.Parents = []string{f.Line.Commits[i-1].SHA}
			}
			f.Line.Commits = append(f.Line.Commits, c)
			f.Line.Heads = append(f.Line.Heads, c.SHA)
			head := fmt.Sprintf("%040x", i+1<<24)
			f.Merges = append(f.Merges, Merge{TaskKey: c.Keys[0], SHA: c.SHA, Head: head, Own: true})
			for k := range 4 {
				f.Verdicts = append(f.Verdicts, Verdict{TaskKey: c.Keys[0], SHA: head, OK: true, Codex: true, At: time.Unix(int64(i*10+k), 0)})
			}
		}
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			for b.Loop() {
				Decide(f)
			}
		})
	}
}
