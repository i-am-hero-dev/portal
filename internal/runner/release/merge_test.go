package release

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A, B and C are commits one after the other; each row publishes B.
func TestManifest_Merge(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	now := t0.Add(10 * time.Hour)
	of := func(name string, platforms ...string) *Manifest {
		at := map[string]time.Duration{"aaaaaaa": 1, "bbbbbbb": 2, "ccccccc": 3}[name] * time.Hour
		m := releaseOf(name, t0.Add(at), platforms...)
		m.CommitTime, m.Commit = t0.Add(at), name+strings.Repeat("0", 33)
		return &m
	}
	over := func(m, old *Manifest) *Manifest { m.WithHistory(old, m.PublishedAt); return m }
	a, both := of("aaaaaaa", mac, linux), []string{mac, linux}
	sawA := map[string]string{mac: "aaaaaaa", linux: "aaaaaaa"}
	for name, c := range map[string]struct {
		old        *Manifest
		seen       map[string]string
		publishes  []string
		mac, linux string
		nothing    bool
		urgent     bool
	}{
		"nobody else":                             {old: a, seen: sawA, publishes: both, mac: "bbbbbbb", linux: "bbbbbbb"},
		"the first of all":                        {publishes: both, mac: "bbbbbbb", linux: "bbbbbbb"},
		"the Mac had both, then the deploy":       {old: over(of("bbbbbbb", mac, linux), a), seen: sawA, publishes: []string{linux}, nothing: true},
		"the deploy had Linux, then the Mac":      {old: over(of("bbbbbbb", linux), a), seen: sawA, publishes: both, mac: "bbbbbbb", linux: "bbbbbbb"},
		"a newer one for Linux":                   {old: over(of("ccccccc", linux), a), seen: sawA, publishes: both, mac: "bbbbbbb", linux: "ccccccc"},
		"a newer one for both":                    {old: over(of("ccccccc", mac, linux), a), seen: sawA, publishes: both, nothing: true},
		"an older one came meanwhile":             {old: of("aaaaaaa", linux), seen: map[string]string{}, publishes: []string{linux}, linux: "bbbbbbb"},
		"an urgent one of the same commit":        {old: over(of("bbbbbbb", linux), a), seen: sawA, publishes: both, urgent: true, mac: "bbbbbbb", linux: "bbbbbbb"},
		"urgent, the other id is shorter":         {old: over(short(of("bbbbbbb", mac, linux)), a), seen: sawA, publishes: both, urgent: true, mac: "bbbbbbb", linux: "bbbbbbb"},
		"urgent, and a newer one begins the same": {old: over(beginsAlike(of("ccccccc", mac, linux)), a), seen: sawA, publishes: both, urgent: true, nothing: true},
		"urgent, the full id is not there":        {old: over(noCommit(of("bbbbbbb", mac, linux)), a), seen: sawA, publishes: both, urgent: true, nothing: true},
		"urgent, but a newer one is there":        {old: over(of("ccccccc", mac, linux), a), seen: sawA, publishes: both, urgent: true, nothing: true},
		"the same commit with a shorter id":       {old: over(short(of("bbbbbbb", mac, linux)), a), seen: sawA, publishes: both, nothing: true},
		"a rollback":                              {old: of("ccccccc", mac, linux), seen: map[string]string{mac: "ccccccc", linux: "ccccccc"}, publishes: both, mac: "bbbbbbb", linux: "bbbbbbb"},
		"the same one again, on purpose":          {old: of("bbbbbbb", linux), seen: map[string]string{linux: "bbbbbbb"}, publishes: []string{linux}, linux: "bbbbbbb"},
	} {
		t.Run(name, func(t *testing.T) {
			b := of("bbbbbbb", c.publishes...)
			b.Urgent = c.urgent
			got := b.Merge(c.old, c.seen, now, byName)
			assert.Len(t, b.Files, len(c.publishes), "it can be merged again")
			if c.nothing {
				require.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, now, got.PublishedAt)
			for p, want := range map[string]string{mac: c.mac, linux: c.linux} {
				if want == "" {
					assert.Nil(t, got.For(p), p)
					continue
				}
				require.NotNil(t, got.For(p), p)
				assert.Equal(t, want, got.For(p).Version, p)
				assert.Equal(t, c.urgent, got.For(p).Urgent, p)
			}
		})
	}
}

// beginsAlike makes m another commit than B whose longer id begins with that of B.
func beginsAlike(m *Manifest) *Manifest {
	m.Version, m.Commit = "bbbbbbbc", "bbbbbbbc"+strings.Repeat("0", 32)
	return m
}

func noCommit(m *Manifest) *Manifest { m.Commit = ""; return m }

func short(m *Manifest) *Manifest { m.Version = m.Version[:6]; return m }

// More releases for Linux alone within the hour than the history keeps.
func TestManifest_ABurstOfOnePlatform(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		second     []string      // the platforms of B, the release before the burst
		before     time.Duration // how long before the burst it was
		mac, linux string        // offered during the burst
		macAfter   string        // offered when B has settled
		linuxAfter string        // and a minute later
	}{
		"B for both still settles":      {[]string{mac, linux}, time.Minute, "aaaaaaa", "aaaaaaa", "bbbbbbb", "bbbbbbb"},
		"B for Linux alone has settled": {[]string{linux}, 2 * time.Hour, "aaaaaaa", "bbbbbbb", "aaaaaaa", "0000001"},
	} {
		t.Run(name, func(t *testing.T) {
			cur := releaseOf("aaaaaaa", t0.Add(-9*time.Hour), mac, linux)
			b := releaseOf("bbbbbbb", t0.Add(-c.before), c.second...)
			b.WithHistory(&cur, b.PublishedAt)
			cur = b
			for i := 1; i <= 2*maxHistory; i++ {
				next := releaseOf(fmt.Sprintf("%07d", i), t0.Add(time.Duration(i)*time.Minute), linux)
				next.WithHistory(&cur, next.PublishedAt)
				cur = next
				require.LessOrEqual(t, len(cur.Previous), maxHistory)
				assert.Equal(t, c.mac, cur.For(mac).Offered(next.PublishedAt, "fffffff").Version)
				assert.Equal(t, c.linux, cur.For(linux).Offered(next.PublishedAt, "fffffff").Version)
			}
			assert.Equal(t, c.macAfter, cur.For(mac).Offered(t0.Add(SettleTime), "fffffff").Version)
			assert.Equal(t, c.linuxAfter, cur.For(linux).Offered(t0.Add(SettleTime+time.Minute), "fffffff").Version)
		})
	}
}

// byName orders the commits of the tests as aaaaaaa, bbbbbbb, ccccccc. A full id, filled up
// with zeros, is the same commit as its short one.
func byName(newer, older string) bool {
	return strings.TrimRight(newer, "0") > strings.TrimRight(older, "0")
}

// Another writer published C for Linux after B was built and checked. Whatever the
// commit times say, B never takes the place of C; and B takes the place of A only when
// it is known to come after it.
func TestManifest_MergeOrdersByHistoryNotByTime(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	now := t0.Add(10 * time.Hour)
	sawA := map[string]string{mac: "aaaaaaa", linux: "aaaaaaa"}
	for name, c := range map[string]struct {
		cur      string
		curAt    time.Duration // the commit time of the other one, B is at 2h
		descends Descends
		want     string
	}{
		"a descendant dated before":   {cur: "ccccccc", curAt: time.Hour, descends: byName, want: "ccccccc"},
		"a descendant dated the same": {cur: "ccccccc", curAt: 2 * time.Hour, descends: byName, want: "ccccccc"},
		"the order is not known":      {cur: "ccccccc", curAt: time.Hour, descends: func(string, string) bool { return false }, want: "ccccccc"},
		"an ancestor dated after":     {cur: "aaaaaab", curAt: 5 * time.Hour, descends: byName, want: "bbbbbbb"},
		"an unknown one dated before": {cur: "aaaaaab", curAt: time.Hour, descends: func(string, string) bool { return false }, want: "aaaaaab"},
	} {
		t.Run(name, func(t *testing.T) {
			old := releaseOf(c.cur, t0.Add(3*time.Hour), linux)
			old.CommitTime = t0.Add(c.curAt)
			b := releaseOf("bbbbbbb", t0.Add(4*time.Hour), mac, linux)
			b.CommitTime = t0.Add(2 * time.Hour)
			got := b.Merge(&old, sawA, now, c.descends)
			require.NotNil(t, got)
			assert.Equal(t, c.want, got.For(linux).Version)
			assert.Equal(t, "bbbbbbb", got.For(mac).Version)
		})
	}
}

// The order is asked with the full ids where they are known: a short one can fit two commits.
func TestManifest_MergeAsksWithFullIDs(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	full := func(name string) string { return name + strings.Repeat("0", 33) }
	for name, c := range map[string]struct{ commit, want string }{
		"known":            {commit: full("ccccccc"), want: full("ccccccc")},
		"an older release": {want: "ccccccc"},
	} {
		t.Run(name, func(t *testing.T) {
			old, b := releaseOf("ccccccc", now, linux), releaseOf("bbbbbbb", now, linux)
			old.Commit, b.Commit = c.commit, full("bbbbbbb")
			var asked []string
			b.Merge(&old, nil, now, func(newer, older string) bool {
				asked = append(asked, newer, older)
				return false
			})
			assert.Equal(t, []string{full("bbbbbbb"), c.want}, asked)
		})
	}
}
