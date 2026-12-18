package model

import "time"

// Outcomes of the auto-merge gate for one PR head sha (HERO-171).
const (
	// AutoMergeMerging: the merge call is about to be (or was) sent. It is
	// written first so a retry after a crash can tell "we merged it" from
	// "somebody else did".
	AutoMergeMerging = "merging"
	// AutoMergeMerged: the PR was squash-merged by the App.
	AutoMergeMerged = "merged"
	// AutoMergeNotMerged: a condition was not met (Reason says which).
	AutoMergeNotMerged = "not_merged"
	// AutoMergeWaiting: the tier gates wait for another PR of the task (Reason
	// says which repo); the PR is judged again when that one is settled.
	AutoMergeWaiting = "waiting"
	// AutoMergeCheckFailed: a check on the head failed; never merged.
	AutoMergeCheckFailed = "check_failed"
)

// MaxAutoMerges bounds the entries kept per task (newest kept).
const MaxAutoMerges = 20

// AutoMerge is the gate's result for one (repo, PR, head sha).
type AutoMerge struct {
	Repo    string    `bson:"repo"`
	Number  int       `bson:"number"`
	SHA     string    `bson:"sha"`
	Outcome string    `bson:"outcome"`
	Reason  string    `bson:"reason,omitempty"`
	Checks  int       `bson:"checks,omitempty"` // checks that passed, for a merge
	At      time.Time `bson:"at"`
}

// FindAutoMerge returns the entry for (repo, number, sha), or nil.
func (d *Delivery) FindAutoMerge(repo string, number int, sha string) *AutoMerge {
	for i := range d.AutoMerges {
		a := &d.AutoMerges[i]
		if a.Repo == repo && a.Number == number && a.SHA == sha {
			return a
		}
	}
	return nil
}

// SetAutoMerge records or replaces the entry of (repo, number, sha); the
// oldest entries drop past MaxAutoMerges.
func (d *Delivery) SetAutoMerge(a AutoMerge) {
	if have := d.FindAutoMerge(a.Repo, a.Number, a.SHA); have != nil {
		*have = a
		return
	}
	d.AutoMerges = append(d.AutoMerges, a)
	if n := len(d.AutoMerges); n > MaxAutoMerges {
		d.AutoMerges = d.AutoMerges[n-MaxAutoMerges:]
	}
}
