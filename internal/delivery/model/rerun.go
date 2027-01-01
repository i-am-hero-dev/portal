package model

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// maxReruns bounds the entries kept per task (newest kept).
const maxReruns = 20

// Rerun is the one second run that iamhero asks for when a check was cut off, by a time
// limit or a cancel, before it had a result. There is one per pull request, head and
// check, or per workflow when a label starts it; it stays when the head goes away and comes back. It is written before GitHub is
// asked.
type Rerun struct {
	Repo   string `bson:"repo"` // owner/name in small letters
	Number int    `bson:"number"`
	SHA    string `bson:"sha"`
	Check  string `bson:"check"`
	// Suite is the check suite: two workflows can have a check of the same name, and a
	// job that runs again stays in its suite.
	Suite int64 `bson:"suite,omitempty"`
	// Label starts the second run when it is put on the pull request again: a new run of
	// the Workflow, with all its jobs, after Run. Empty: the job itself runs again.
	Label    string `bson:"label,omitempty"`
	Workflow int64  `bson:"workflow,omitempty"`
	Run      int64  `bson:"run,omitempty"`
	// Job is the run that was cut off, by its id at GitHub, and Why is how.
	Job int64  `bson:"job"`
	URL string `bson:"url,omitempty"`
	// Started is when that run began. When another job of the workflow runs again, GitHub
	// lists this one once more, with a new id and the same start.
	Started time.Time `bson:"started,omitempty"`
	Why     string    `bson:"why,omitempty"`
	// Step is set instead of Why when the run ended before its tests: the step that broke.
	Step string `bson:"step,omitempty"`
	// Try names the look that asks; At is when it began.
	Try bson.ObjectID `bson:"try"`
	At  time.Time     `bson:"at"`
	// Asked: GitHub answered that it runs the job again, or that the label is on.
	Asked bool `bson:"asked,omitempty"`
	// Again: this is the second try to ask, as no run came. There is no third.
	Again bool `bson:"again,omitempty"`
}

func (r *Rerun) same(o *Rerun) bool {
	if r.Number != o.Number || r.SHA != o.SHA || !strings.EqualFold(r.Repo, o.Repo) {
		return false
	}
	switch {
	case r.Label == "" && o.Label == "":
		return r.Check == o.Check && r.Suite == o.Suite
	case r.Workflow != 0 && o.Workflow != 0:
		return r.Workflow == o.Workflow
	}
	return r.Suite == o.Suite // one of them is of an older version, which knew no workflow
}

// Is: the run with this id and start is the one that was cut off.
func (r *Rerun) Is(id int64, started time.Time) bool {
	return id == r.Job || !started.IsZero() && started.Equal(r.Started)
}

func (d *Delivery) rerunAt(r *Rerun) int {
	for i := range d.Reruns {
		if d.Reruns[i].same(r) {
			return i
		}
	}
	return -1
}

// RerunOf is the second run of the check, or of the workflow when a label starts it, that
// want names; nil when none was asked for.
func (d *Delivery) RerunOf(want *Rerun) *Rerun {
	if i := d.rerunAt(want); i >= 0 {
		return &d.Reruns[i]
	}
	return nil
}

// Due says whether the second run may be asked for once more, as it did not come.
// ErrAskedJustNow: it may still show up. ErrNoRun: this was the second try to ask.
func (r *Rerun) Due(now time.Time) error {
	switch {
	case now.Before(r.At.Add(CIStartGrace)):
		return ErrAskedJustNow
	case r.Again:
		return ErrNoRun
	}
	return nil
}

// StartRerun writes a copy of the try r over seen, the entry it was decided on (nil = there was
// none), when that one is Due. ErrOvertaken: another look wrote one meanwhile.
// Whether r is the second try, and that GitHub has not answered it yet, it sets itself
// from the stored entry: a caller cannot make a first try count as the second, or a
// second as the first and so get a third. r itself stays as it is: it may be the stored one.
func (d *Delivery) StartRerun(r, seen *Rerun) error {
	try := *r
	try.Asked = false
	i := d.rerunAt(r)
	if i < 0 && seen == nil {
		try.Again = false
		d.Reruns = append(d.Reruns, try)
		if n := len(d.Reruns) - maxReruns; n > 0 {
			d.Reruns = slices.Delete(d.Reruns, 0, n)
		}
		return nil
	}
	if i < 0 || seen == nil || d.Reruns[i].Try != seen.Try {
		return ErrOvertaken
	}
	if err := d.Reruns[i].Due(r.At); err != nil {
		return err
	}
	try.Again = true // Due refuses a stored second try, so this is the second
	d.Reruns[i] = try
	return nil
}

// DropRerun takes back the try r, whose call to GitHub was never made, and puts back what
// it was written over. ErrGone: r is not there.
func (d *Delivery) DropRerun(r, before *Rerun) error {
	i := d.rerunAt(r)
	if i < 0 || d.Reruns[i].Try != r.Try {
		return ErrGone
	}
	if before != nil {
		d.Reruns[i] = *before
	} else {
		d.Reruns = slices.Delete(d.Reruns, i, i+1)
	}
	return nil
}

// RerunAsked records that GitHub took the try r. ErrGone: r is not there.
func (d *Delivery) RerunAsked(r *Rerun) error {
	i := d.rerunAt(r)
	if i < 0 || d.Reruns[i].Try != r.Try {
		return ErrGone
	}
	d.Reruns[i].Asked = true
	return nil
}
