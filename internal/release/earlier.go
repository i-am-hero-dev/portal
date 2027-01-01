package release

import "iamhero.dev/internal/release/model"

// earlier are the commits before the candidate at j that still pass its own test, newest first.
// All of them: a deploy asks about one, however many were merged since it began to build.
// A candidate after them does not prove it: it can hold the fix of a commit that was sent back.
func (r *reviews) earlier(line *model.Line, green *greens, j int) []*model.Commit {
	var out []*model.Commit
	for i := j - 1; i >= 0; i-- {
		c := &line.Commits[i]
		if c.OnBranch && line.WasHead(c.SHA) && green.lacks[i] < 0 && r.firstBlock(i) == nil {
			out = append(out, c)
		}
	}
	return out
}
