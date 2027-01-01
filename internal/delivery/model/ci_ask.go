package model

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// CIAsk is the head of a pull request that iamhero last put the label on that starts
// its checks. There is one per pull request. It is written before the label is put on.
type CIAsk struct {
	Repo   string    `bson:"repo"` // owner/name in small letters
	Number int       `bson:"number"`
	SHA    string    `bson:"sha,omitempty"` // empty: only the lease was ever taken
	At     time.Time `bson:"at"`
	// Since is when the checks of this head were first asked for, before GitHub was called:
	// its answer can come long after the run began. Use Began, older records lack it.
	Since time.Time `bson:"since,omitempty"`
	// Put: GitHub answered that the label is on. Without it the label may be missing
	// because it never got there; with it somebody took it off.
	Put bool `bson:"put,omitempty"`
	// Again: this is the second label for the head, as no run came. There is no third.
	Again bool `bson:"again,omitempty"`

	// Lease is held by the one that may change the label now, until LeaseEnds.
	Lease     bson.ObjectID `bson:"lease,omitempty"`
	LeaseEnds time.Time     `bson:"leaseEnds,omitempty"`
}

// Began is the time from which a run on the head can be one that the label started.
func (a *CIAsk) Began() time.Time {
	if a.Since.IsZero() {
		return a.At
	}
	return a.Since
}

func (d *Delivery) ciEntry(repo string, number int) *CIAsk {
	i := slices.IndexFunc(d.CIAsks, func(a CIAsk) bool { return a.Number == number && strings.EqualFold(a.Repo, repo) }) //nolint:gocritic // a handful of small rows
	if i < 0 {
		return nil
	}
	return &d.CIAsks[i]
}

// CIAskOf is what was asked for a pull request, nil when its checks never were.
func (d *Delivery) CIAskOf(repo string, number int) *CIAsk {
	if a := d.ciEntry(repo, number); a != nil && a.SHA != "" {
		return a
	}
	return nil
}

const (
	// CIStartGrace is how long GitHub may take to show a run. One that waits for a machine
	// is shown at once, as queued.
	CIStartGrace = 2 * time.Minute
	// CIAskAgain is when the label is put on anew, once, for a run that never came: the
	// workflow may be switched on by now, and GitHub does not make up for a lost event.
	// Only once, for a run whose check has another name would come each time.
	CIAskAgain = 10 * time.Minute
)

// MayAskCI says whether the checks of a head may be asked for now, and whether that is the
// second time. labelled: the label is on. ErrAskedJustNow: the run may still show up.
// ErrNoRun: it did not come, and there is no other try, or not yet.
func (d *Delivery) MayAskCI(repo string, number int, sha string, labelled bool, now time.Time) (again bool, err error) {
	asked := d.CIAskOf(repo, number)
	if asked == nil || asked.SHA != sha {
		return false, nil
	}
	if !asked.Put && !labelled { // that label never got there
		return asked.Again, nil
	}
	switch age := now.Sub(asked.At); {
	case age < CIStartGrace:
		return false, ErrAskedJustNow
	case asked.Again, labelled && age < CIAskAgain:
		return false, ErrNoRun
	}
	return true, nil
}

// AskCI records that the checks of a head are asked for at now, in place of an earlier head
// of the same pull request. Only the holder of the lease may (ErrLeaseLost), and only when
// MayAskCI allows it.
func (d *Delivery) AskCI(repo string, number int, sha string, labelled bool, lease bson.ObjectID, now time.Time) error {
	have, err := d.leasedBy(repo, number, lease)
	if err != nil {
		return err
	}
	again, err := d.MayAskCI(repo, number, sha, labelled, now)
	if err != nil {
		return err
	}
	since := now
	if have.SHA == sha {
		since = have.Began()
	}
	have.SHA, have.At, have.Since, have.Again, have.Put = sha, now, since, again, false
	return nil
}

// AskCIFirst records the first ask for the checks of a head, before a label starts a new
// run. ErrUnchanged: this head was asked for already, so nothing is written, also not by a
// writer without the lease. ErrLeaseLost: a write was needed and the writer has no lease.
func (d *Delivery) AskCIFirst(repo string, number int, sha string, lease bson.ObjectID, now time.Time) error {
	if asked := d.CIAskOf(repo, number); asked != nil && asked.SHA == sha {
		return ErrUnchanged
	}
	return d.AskCI(repo, number, sha, false, lease, now)
}

// LabelPut records that GitHub has put on the label that AskCI asked for. ErrLeaseLost: the
// writer has no lease any more. ErrGone: the checks of another head were asked for.
func (d *Delivery) LabelPut(repo string, number int, sha string, lease bson.ObjectID, now time.Time) error {
	have, err := d.leasedBy(repo, number, lease)
	switch {
	case err != nil:
		return err
	case have.SHA != sha:
		return ErrGone
	}
	have.Put, have.At = true, now
	return nil
}

// leasedBy is the entry of a pull request while lease holds it. A lease that is over its
// time counts until another one takes over.
func (d *Delivery) leasedBy(repo string, number int, lease bson.ObjectID) (*CIAsk, error) {
	have := d.ciEntry(repo, number)
	if have == nil || lease.IsZero() || have.Lease != lease {
		return nil, ErrLeaseLost
	}
	return have, nil
}

// LockCI takes the lease of a pull request's label. ErrLeased: another one holds it.
func (d *Delivery) LockCI(repo string, number int, lease bson.ObjectID, now, ends time.Time) error {
	have := d.ciEntry(repo, number)
	if have == nil {
		d.CIAsks = append(d.CIAsks, CIAsk{Repo: repo, Number: number})
		have = &d.CIAsks[len(d.CIAsks)-1]
	}
	if !have.Lease.IsZero() && now.Before(have.LeaseEnds) {
		return ErrLeased
	}
	have.Lease, have.LeaseEnds = lease, ends
	return nil
}

// UnlockCI ends the lease. ErrLeaseLost: another one has taken it over, or it was ended.
func (d *Delivery) UnlockCI(repo string, number int, lease bson.ObjectID) error {
	have, err := d.leasedBy(repo, number, lease)
	if err != nil {
		return err
	}
	have.Lease, have.LeaseEnds = bson.ObjectID{}, time.Time{}
	return nil
}
