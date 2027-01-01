package release

import (
	"cmp"
	"time"
)

// SettleTime is how long a release waits before runners are told about it.
const SettleTime = time.Hour

// maxHistory caps Previous when many releases are published inside one
// settle window.
const maxHistory = 10

// Settled reports whether runners may be offered this release at now: it is
// urgent, has no publish time (an older runner-release), or is SettleTime old.
func (m *Manifest) Settled(now time.Time) bool {
	return m.Urgent || m.PublishedAt.IsZero() || now.Sub(m.PublishedAt) >= SettleTime
}

// For returns the releases that have a binary for platform, as if there were no
// others: the newest of them, with the older ones in Previous. nil when there is none.
func (m *Manifest) For(platform string) *Manifest {
	var out *Manifest
	for _, c := range append([]Manifest{*m}, m.Previous...) {
		if _, ok := c.Files[platform]; !ok {
			continue
		}
		c.Previous = nil
		if out == nil {
			out = &c
		} else {
			out.Previous = append(out.Previous, c)
		}
	}
	return out
}

// Offered returns the release to offer a runner on version at now: the
// newest of m and its Previous that has settled, or nil when there is none.
// It is m itself in the calm case (no deploy in the last hour). Walking from
// the newest down, reaching the runner's own version first means the runner
// is already on the newest settled release or ahead of it, so nothing is
// offered: a runner never goes back to an older release. A version that is
// not in the manifest is judged by the runner itself (by commit time).
func (m *Manifest) Offered(now time.Time, version string) *Manifest {
	candidates := append([]Manifest{*m}, m.Previous...)
	for i := range candidates {
		c := &candidates[i]
		if c.Version == version {
			return nil
		}
		if c.Settled(now) {
			return c
		}
	}
	return nil
}

// Descends says whether the commit newer comes after older in the history (older is an
// ancestor of newer). false also when that cannot be told.
type Descends func(newer, older string) bool

// Merge returns the manifest to store when m is published over old, nil when old has all
// of m already. Another writer may have been there since: seen has the version of each
// platform before m was built. A platform that has another one by now keeps it, unless m
// is known to come after it in the history (descends), or both have the full id of the
// same commit and only m is urgent. Commit times do not order them: a commit can be
// dated before its parent. When the order cannot be told, the other one stays: it was checked against
// production by its writer, m was not checked against it. A platform that is still as
// seen is replaced, also by an older commit: that is a rollback.
func (m *Manifest) Merge(old *Manifest, seen map[string]string, now time.Time, descends Descends) *Manifest {
	out := *m
	out.PublishedAt, out.Previous = now, nil
	out.Files = map[string]File{}
	for p, f := range m.Files {
		if old != nil {
			cur := old.For(p)
			if cur != nil && cur.Version != seen[p] && !m.replaces(cur, descends) {
				continue
			}
		}
		out.Files[p] = f
	}
	if len(out.Files) == 0 {
		return nil
	}
	out.WithHistory(old, now)
	return &out
}

// replaces says whether m may take the place of cur, which another writer published.
func (m *Manifest) replaces(cur *Manifest, descends Descends) bool {
	if m.Commit != "" && m.Commit == cur.Commit {
		return m.Urgent && !cur.Urgent
	}
	return descends != nil && descends(m.commitID(), cur.commitID())
}

// commitID is the most exact id there is of the commit: the short one can fit another too.
func (m *Manifest) commitID() string { return cmp.Or(m.Commit, m.Version) }

// WithHistory sets m.Previous from the manifest it replaces (old, nil when
// there is none) as of now, the new release's publish time. A release whose
// platforms all have a newer one that has settled can never be offered again
// and is left out. Past maxHistory entries those go that no platform needs.
func (m *Manifest) WithHistory(old *Manifest, now time.Time) {
	m.Previous = nil
	if old == nil {
		return
	}
	var chain []Manifest
	settled := map[string]bool{} // platforms with a settled release so far
	for _, c := range append([]Manifest{*old}, old.Previous...) {
		useful := false
		for p := range c.Files {
			useful = useful || !settled[p]
		}
		if !useful {
			continue
		}
		c.Previous = nil
		chain = append(chain, c)
		if c.Settled(now) {
			for p := range c.Files {
				settled[p] = true
			}
		}
	}
	needed := neededOf(chain, now)
	others := maxHistory - len(needed)
	for i := range chain {
		if !needed[i] {
			if others <= 0 {
				continue
			}
			others--
		}
		m.Previous = append(m.Previous, chain[i])
	}
}

// neededOf returns which of the releases, newest first, some platform needs: its newest,
// the oldest of those that still settle, which is the next to be offered, and the
// newest that has settled, which is offered until then.
func neededOf(chain []Manifest, now time.Time) map[int]bool {
	needed := map[int]bool{}
	pending := map[string]int{}  // the oldest one that still settles
	settled := map[string]bool{} // whether the settled one was there
	for i := range chain {
		for p := range chain[i].Files {
			_, seen := pending[p]
			switch {
			case settled[p]:
			case chain[i].Settled(now):
				settled[p], needed[i] = true, true
			default:
				if !seen {
					needed[i] = true // the newest
				}
				pending[p] = i
			}
		}
	}
	for _, i := range pending {
		needed[i] = true
	}
	return needed
}
