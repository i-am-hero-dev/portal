package model

import (
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// CIResult is how the check of a pull request ended at its head: the check that the repo
// names in .iamhero/ci.yaml. Only a run that passed or failed is a result.
type CIResult struct {
	RunID     int64     `bson:"runID"`
	Check     string    `bson:"check"`
	Passed    bool      `bson:"passed"`
	URL       string    `bson:"url,omitempty"`
	StartedAt time.Time `bson:"startedAt"`
	EndedAt   time.Time `bson:"endedAt"`
	// Base is the commit of the base branch and Tested the merge of the head into it, the
	// commit that the run checked out. Both are empty when the run did not tell.
	Base   string `bson:"base,omitempty"`
	Tested string `bson:"tested,omitempty"`
	// Failed is the first test that failed and Error what it said, as the run tells it.
	Failed string `bson:"failed,omitempty"`
	Error  string `bson:"error,omitempty"`
}

// CIDue marks a pull request whose check ended and whose result is still to be read. It is
// stored before the read is started, so that a start that fails is not forgotten.
type CIDue struct {
	ID bson.ObjectID `bson:"id"` // of the event that asked, so that a read answers no later one
	At time.Time     `bson:"at"`
}

// AskResult marks the pull requests in repo whose head is sha, and reports whether there is one.
func (d *Delivery) AskResult(repo, sha string, due CIDue) bool {
	numbers := d.HeadPRs(repo, sha)
	for _, n := range numbers {
		own := due
		d.FindPR(repo, n).CIDue = &own
	}
	return len(numbers) > 0
}

// ResultsDue are the marks set by the time until of the pull requests in repo whose head is
// sha, by number.
func (d *Delivery) ResultsDue(repo, sha string, until time.Time) map[int]bson.ObjectID {
	due := map[int]bson.ObjectID{}
	for _, n := range d.HeadPRs(repo, sha) {
		if p := d.FindPR(repo, n); p.CIDue != nil && !p.CIDue.At.After(until) {
			due[n] = p.CIDue.ID
		}
	}
	return due
}

// ResultsRead takes the marks off that are still those of seen, and reports whether one was.
func (d *Delivery) ResultsRead(repo, sha string, seen map[int]bson.ObjectID) bool {
	taken := false
	for _, n := range d.HeadPRs(repo, sha) {
		if p := d.FindPR(repo, n); p.CIDue != nil && p.CIDue.ID == seen[n] {
			p.CIDue, taken = nil, true
		}
	}
	return taken
}

// After reports whether r is of a later run than o: the one that started last counts, and
// of two that started at once the one with the higher id. When they ended says nothing.
func (r *CIResult) After(o *CIResult) bool {
	if !r.StartedAt.Equal(o.StartedAt) {
		return r.StartedAt.After(o.StartedAt)
	}
	return r.RunID > o.RunID
}

// TakeCI keeps r as the result of a pull request, open or not, whose head is sha.
// ErrOvertaken: it has another head, or the result of a later run. ErrUnchanged: it has r.
func (d *Delivery) TakeCI(repo string, number int, sha string, r *CIResult) error {
	p := d.FindPR(repo, number)
	switch {
	case p == nil || sha == "" || p.HeadSHA != sha:
		return ErrOvertaken
	case p.CI != nil && p.CI.Check == r.Check && p.CI.After(r): // a result of another check is outdated
		return ErrOvertaken
	case p.CI != nil && *p.CI == *r:
		return ErrUnchanged
	}
	next := *r
	p.CI = &next
	return nil
}

// HeadPRs are the numbers of the pull requests in repo whose head is sha.
func (d *Delivery) HeadPRs(repo, sha string) []int {
	var out []int
	for i := range d.PRs {
		if p := &d.PRs[i]; sha != "" && p.HeadSHA == sha && strings.EqualFold(p.Repo, repo) {
			out = append(out, p.Number)
		}
	}
	return out
}
