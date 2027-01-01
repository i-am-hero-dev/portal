package release

import (
	"cmp"
	"slices"
	"time"

	"iamhero.dev/internal/delivery"
	taskmodel "iamhero.dev/internal/task/model"
)

// AsksOthers reports whether the verdicts of other tasks can change the answer: the
// task's own refuse the close.
func (f *CloseFacts) AsksOthers() bool {
	if n := newestCounting(f.Verdicts); n == nil || !n.OK {
		return false // the close is refused before a commit is asked about
	}
	return f.reviewMissing() != ""
}

// accepted is the ok of the commit: one of the task's own, else one of another task. A
// commit below a merged head takes what its needs say, whoever gave the oks.
func (f *CloseFacts) accepted(c lastCommit) *Verdict {
	if !taskmodel.BelowMerged(f.lines(), c.asked()) {
		if ok := f.okOf(c); ok != nil {
			return ok
		}
		if len(f.Covering) == 0 {
			return nil
		}
	}
	return f.neededOK(c, time.Time{})
}

// acceptedSince: an ok of the commit was given at since or later. An older one of the
// task's own does not hide a newer one of another task.
func (f *CloseFacts) acceptedSince(c lastCommit, since time.Time) bool {
	fresh := func(ok *Verdict) bool { return ok != nil && !ok.At.Before(since) }
	return fresh(f.accepted(c)) || len(f.Covering) > 0 && fresh(f.neededOK(c, since))
}

// lines are those read with the other tasks, else the task's own.
func (f *CloseFacts) lines() []taskmodel.Line {
	if f.Lines == nil && f.Delivery != nil {
		return delivery.Lines(f.Delivery)
	}
	return f.Lines
}

// asked: a merge whose commit is not known yet is asked about by its head.
func (c lastCommit) asked() string { return cmp.Or(c.sha, c.head) }

// neededOK takes an ok for every need of the commit: one the task's own verdicts give at
// since or later, else one read together with the others'. So what is borrowed for one need
// reopens no other. It is the newest of them, nil when one is missing.
func (f *CloseFacts) neededOK(c lastCommit, since time.Time) (newest *Verdict) {
	all := slices.Concat(f.Verdicts, f.Covering)
	for _, n := range taskmodel.Needs(f.lines(), c.asked()) {
		if c.work != "" {
			n.Work = append(slices.Clip(n.Work), c.work)
		}
		ok := okFor(f.Verdicts, n)
		if ok == nil || ok.At.Before(since) {
			ok = cmp.Or(okFor(all, n), ok)
		}
		if ok == nil {
			return nil
		}
		if newest == nil || ok.At.After(newest.At) {
			newest = ok
		}
	}
	return newest
}

// okFor is the newest ok on an end of the need, when it is strictly later than every back
// on its work, or on nothing at all. A withdrawal is about the commit whose ok it takes back.
func okFor(all []Verdict, n taskmodel.Need) *Verdict {
	var ok, back *Verdict
	for i := range all {
		v := &all[i]
		at := cmp.Or(v.SHA, v.TakesBack)
		names := func(shas []string) bool {
			return slices.ContainsFunc(shas, func(sha string) bool { return sameCommit(sha, at) })
		}
		switch {
		case v.Void():
		case v.OK:
			if names(n.Ends) && (ok == nil || v.At.After(ok.At)) {
				ok = v
			}
		case names(n.Work) || at == "" && v.Report.IsZero():
			if back == nil || v.At.After(back.At) {
				back = v
			}
		}
	}

	if ok == nil || back != nil && !ok.At.After(back.At) {
		return nil
	}
	return ok
}
