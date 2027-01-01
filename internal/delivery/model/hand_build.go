package model

import (
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MaxHandBuilds bounds the builds that the owner can ask for on one head, beside the one
// that iamhero starts by itself. A refused one does not count.
const MaxHandBuilds = 2

// BuildAskedFor is how long a wish may wait for a look. After it, it is not started any
// more and may be asked for again.
const BuildAskedFor = 10 * time.Minute

// maxBuildEntries bounds the entries kept per task (newest kept).
const maxBuildEntries = 20

// What a build that the owner asked for came to.
const (
	BuildAsked     = "asked"
	BuildReserved  = "reserved"  // a look took it; the label is not confirmed
	BuildRequested = "requested" // GitHub took the label
	BuildRunning   = "running"   // the new run is listed
	BuildEnded     = "ended"
	BuildRefused   = "refused"
)

// HandBuild is one more run of the build check of a head that the owner asked for. The hub
// writes it, the auto-merge starts it by the label.
type HandBuild struct {
	ID     bson.ObjectID `bson:"id"`
	Repo   string        `bson:"repo"`
	Number int           `bson:"number"`
	SHA    string        `bson:"sha"`
	ByID   string        `bson:"byID,omitempty"`
	// Asker names the key of an agent that asked, "" = the owner.
	Asker string    `bson:"asker,omitempty"`
	At    time.Time `bson:"at"`
	State string    `bson:"state"`
	// Why says why a refused one was not started.
	Why string `bson:"why,omitempty"`
	// Workflow and Run are the run that the new one replaces, Ended how that one had ended.
	// StartedAt is when a look took the entry.
	Ended     string    `bson:"ended,omitempty"`
	Workflow  int64     `bson:"workflow,omitempty"`
	Run       int64     `bson:"run,omitempty"`
	StartedAt time.Time `bson:"startedAt,omitempty"`
	// LabelledAt is when GitHub took the label, zero while that has no answer.
	LabelledAt time.Time `bson:"labelledAt,omitempty"`
	// NewRun is the first run seen after Run: the entry follows it and no other.
	NewRun int64 `bson:"newRun,omitempty"`
	// Result is how NewRun ended.
	Result  string    `bson:"result,omitempty"`
	EndedAt time.Time `bson:"endedAt,omitempty"`
}

// Tried says whether the label may have been put on for it, so it counts.
func (b *HandBuild) Tried() bool { return b.State != BuildAsked && b.State != BuildRefused }

// Unconfirmed says whether no run of it was seen yet, so the attempt can be given back.
func (b *HandBuild) Unconfirmed() bool {
	return b.State == BuildReserved || b.State == BuildRequested
}

var (
	ErrBuildAsked = errors.New("a build was asked for and has not started yet")
	ErrBuildsUsed = errors.New("both builds by hand are used on this commit")
)

// Builds are the entries of the head in the records, the oldest first.
func Builds(recs []Delivery, repo string, number int, sha string) []HandBuild {
	var out []HandBuild
	for i := range recs {
		for _, b := range recs[i].Builds {
			if b.Number == number && b.SHA == sha && strings.EqualFold(b.Repo, repo) {
				out = append(out, b)
			}
		}
	}
	slices.SortStableFunc(out, func(x, y HandBuild) int { return x.At.Compare(y.At) }) //nolint:gocritic // a handful
	return out
}

// CanBuild says whether one more may be asked for after these.
func CanBuild(builds []HandBuild, now time.Time) error {
	used := 0
	for i := range builds {
		switch {
		case builds[i].Waits(now):
			return ErrBuildAsked
		case builds[i].Tried():
			used++
		}
	}
	if used >= MaxHandBuilds {
		return ErrBuildsUsed
	}
	return nil
}

// Waits says whether a look may still start it.
func (b *HandBuild) Waits(now time.Time) bool {
	return b.State == BuildAsked && now.Before(b.At.Add(BuildAskedFor))
}

// AddBuild keeps b, unless one more may not be asked for after those of the record and of others.
func (d *Delivery) AddBuild(b *HandBuild, others []HandBuild) error {
	if err := CanBuild(append(Builds([]Delivery{*d}, b.Repo, b.Number, b.SHA), others...), b.At); err != nil {
		return err
	}
	d.Builds = append(d.Builds, *b)
	if n := len(d.Builds) - maxBuildEntries; n > 0 {
		d.Builds = slices.Delete(d.Builds, 0, n)
	}
	return nil
}

func (d *Delivery) build(id bson.ObjectID) *HandBuild {
	for i := range d.Builds {
		if d.Builds[i].ID == id {
			return &d.Builds[i]
		}
	}
	return nil
}

// TakeBuild marks an asked build started, before the label is touched: one look only does.
func (d *Delivery) TakeBuild(id bson.ObjectID, workflow, run int64, ended string, at time.Time) error {
	b := d.build(id)
	if b == nil || b.State != BuildAsked {
		return ErrGone
	}
	b.State, b.Workflow, b.Run, b.Ended, b.StartedAt = BuildReserved, workflow, run, ended, at
	return nil
}

// ConfirmBuild says that GitHub took the label. A look may have seen the run meanwhile.
func (d *Delivery) ConfirmBuild(id bson.ObjectID, at time.Time) error {
	b := d.build(id)
	if b == nil || !b.Tried() {
		return ErrGone
	}
	if b.State == BuildReserved {
		b.State = BuildRequested
	}
	b.LabelledAt = at
	return nil
}

// RunBuild says that its run is listed.
func (d *Delivery) RunBuild(id bson.ObjectID, run int64) error {
	b := d.build(id)
	if b == nil || !b.Unconfirmed() {
		return ErrGone
	}
	b.State, b.NewRun = BuildRunning, run
	return nil
}

// EndBuild keeps how its run ended.
func (d *Delivery) EndBuild(id bson.ObjectID, run int64, result string, at time.Time) error {
	b := d.build(id)
	if b == nil || !b.Unconfirmed() && b.State != BuildRunning || b.NewRun != 0 && b.NewRun != run {
		return ErrGone
	}
	b.State, b.NewRun, b.Result, b.EndedAt = BuildEnded, run, result, at
	return nil
}

// GiveBackBuild refuses one of which no run was ever seen, so it does not count.
func (d *Delivery) GiveBackBuild(id bson.ObjectID, why string) error {
	if b := d.build(id); b == nil || !b.Unconfirmed() {
		return ErrGone
	}
	return d.RefuseBuild(id, why)
}

// ListedBy is when the run of an unconfirmed one has to be listed. A label call without an
// answer may still be open, so that one has as long as a wish.
func (b *HandBuild) ListedBy() time.Time {
	if b.LabelledAt.IsZero() {
		return b.StartedAt.Add(BuildAskedFor)
	}
	return b.LabelledAt.Add(CIStartGrace)
}

// Followed says whether a taken one still counts as going on when no look wrote its end.
func (b *HandBuild) Followed(now time.Time) bool {
	return now.Before(b.StartedAt.Add(buildShownRunning))
}

// RefuseBuild says why a build was not started, also when a run of another is listed; one
// with a result stays.
func (d *Delivery) RefuseBuild(id bson.ObjectID, why string) error {
	b := d.build(id)
	if b == nil || b.State == BuildRefused || b.State == BuildEnded {
		return ErrGone
	}
	b.State, b.Why = BuildRefused, why
	return nil
}

// BuildCheck is the result of the build check of the head, as the last look named that
// check, and whether it ended so that it can be built again.
func (p *PR) BuildCheck() (c PRCheck, red bool) {
	g := p.GateNow()
	if g == nil || g.Build == "" {
		return PRCheck{}, false
	}
	i := slices.IndexFunc(p.Checks, func(c PRCheck) bool { return c.Name == g.Build })
	if i < 0 {
		return PRCheck{}, false
	}
	return p.Checks[i], slices.Contains([]string{"failure", "cancelled", "timed_out"}, p.Checks[i].Conclusion)
}

// buildShownRunning is how long a taken build counts as running when no look wrote its end.
const buildShownRunning = 2 * time.Hour

// BuildInFlight is the taken one that has no result yet, nil when there is none.
func BuildInFlight(builds []HandBuild, now time.Time) *HandBuild {
	for i := range builds {
		b := &builds[i]
		if (b.Unconfirmed() || b.State == BuildRunning) && b.Followed(now) {
			return b
		}
	}
	return nil
}

// Unfinished says whether a look still has something to do with a build of the head: to start
// an asked one, or to follow a taken one to its end.
func (d *Delivery) Unfinished(repo string, number int, sha string, now time.Time) bool {
	builds := Builds([]Delivery{*d}, repo, number, sha)
	return slices.ContainsFunc(builds, func(b HandBuild) bool { return b.Waits(now) }) || //nolint:gocritic // a handful
		BuildInFlight(builds, now) != nil
}

// BuiltGreen says whether the last one ended green after the red check was seen.
func BuiltGreen(builds []HandBuild, check PRCheck) bool {
	n := len(builds)
	return n > 0 && builds[n-1].State == BuildEnded && builds[n-1].Result == "success" && check.At.Before(builds[n-1].EndedAt)
}
