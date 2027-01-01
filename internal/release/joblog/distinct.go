package joblog

import "iamhero.dev/internal/release/model"

// distinct collects failures in their order, each once. A test stands once for each of its
// errors, and without an error only while none is known.
type distinct struct {
	all      []model.Failure
	seen     map[model.Failure]bool
	named    map[string]bool
	wordless map[string]int // where in all a test without an error is
}

// add reports whether f says something new.
func (d *distinct) add(f model.Failure) bool {
	if d.seen == nil {
		d.seen, d.named, d.wordless = map[model.Failure]bool{}, map[string]bool{}, map[string]int{}
	}
	if d.seen[f] || f.Error == "" && d.named[f.Test] {
		return false
	}
	d.seen[f], d.named[f.Test] = true, true
	at, waits := d.wordless[f.Test]
	switch {
	case f.Error == "":
		d.wordless[f.Test] = len(d.all)
	case waits:
		d.all[at].Error = f.Error
		delete(d.wordless, f.Test)
		return true
	}
	d.all = append(d.all, f)
	return true
}
