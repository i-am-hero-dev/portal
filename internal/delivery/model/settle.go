package model

import (
	"slices"
	"time"
)

// SettlePR records that GitHub has a pull request closed or merged, and reports whether
// the record changed. In the record of another task than the one of its branch it only
// becomes closed: whether the work of that task went in with the merge has to be proven
// first, see TieWork. merge is the commit that the merge made, "" when it is not known.
func (d *Delivery) SettlePR(repo string, number int, live Live, merge string, at time.Time) bool {
	if live.State == PROpen || d.FindPR(repo, number) == nil {
		return false
	}
	d.PRs = slices.Clone(d.PRs)
	p := d.FindPR(repo, number)
	if d.TaskKey == "" || p.Branch != "" && !p.OfTask(d.TaskKey) {
		if p.State != PROpen {
			return false
		}
		p.State, p.At = PRClosed, at
		return true
	}
	if p.State == PRMerged && (p.MergeSHA != "" || merge == "") || p.State == live.State && live.State == PRClosed {
		return false
	}
	d.confirm(p, live, at)
	p.Looks++ // the state changed, as in follow
	if live.State == PRMerged {
		merged := *p
		merged.MergeSHA = merge
		d.MergePR(&merged)
	}
	return true
}
