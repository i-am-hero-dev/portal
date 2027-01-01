package runnercli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// overlap is how the place of one path entry lies to that of another.
type overlap int

const (
	placesApart  overlap = iota
	samePlace            // one place, under two kinds or two spellings
	holdsSecond          // the second lies in the first
	liesInSecond         // the first lies in the second
)

// lookups looks each path up once, for the length of one locked write.
type lookups map[string]lookedAt

type lookedAt struct {
	fi   os.FileInfo
	gone bool // nothing is there; false with no fi: it could not be looked at
}

func (p lookups) at(path string) lookedAt {
	got, ok := p[path]
	if !ok {
		fi, err := os.Lstat(path)
		got = lookedAt{fi: fi, gone: errors.Is(err, os.ErrNotExist)}
		p[path] = got
	}
	return got
}

// same asks the file system: a volume may ignore case or the way an accent is written.
// When it cannot tell, names that differ only in case count as one: that removes nothing.
func (p lookups) same(a, b string) bool {
	if a == b {
		return true
	}
	x, y := p.at(a), p.at(b)
	switch {
	case x.fi != nil && y.fi != nil:
		return os.SameFile(x.fi, y.fi)
	case x.gone != y.gone && (x.fi != nil || y.fi != nil):
		return false
	}
	return strings.EqualFold(a, b)
}

// of compares two keys. Docker ids overlap with nothing.
func (p lookups) of(a, b string) overlap {
	if !strings.HasPrefix(a, "/") || !strings.HasPrefix(b, "/") {
		return placesApart
	}
	da, db := strings.Count(a, "/"), strings.Count(b, "/")
	switch {
	case da == db && p.same(a, b):
		return samePlace
	case da < db && p.same(a, upTo(b, da)):
		return holdsSecond
	case da > db && p.same(upTo(a, db), b):
		return liesInSecond
	}
	return placesApart
}

// upTo cuts an absolute clean path after its first n names.
func upTo(path string, n int) string {
	for i := range len(path) {
		if path[i] == '/' {
			if n == 0 {
				return path[:i]
			}
			n--
		}
	}
	return path
}

// reservedOver: a cleaner is removing the entry id at key, or something in or around it.
func reservedOver(rs []Resource, id, key string) bool {
	at := lookups{}
	for i := range rs {
		if rs[i].Reservation != nil && (rs[i].ID == id || at.of(key, rs[i].Key) != placesApart) {
			return true
		}
	}
	return false
}

// sharing is the id of an entry other than id that has the place of key, "" when none has.
func sharing(rs []Resource, id, key string) string {
	at := lookups{}
	for i := range rs {
		if rs[i].ID != id && at.of(key, rs[i].Key) == samePlace {
			return rs[i].ID
		}
	}
	return ""
}

// removable says why rs[i] may not be removed now, "" when it may. A folder goes with all that
// is in it, so an entry inside goes first, on its own. One around it has to be free as well:
// who uses that one uses this too.
func removable(at lookups, rs []Resource, i int, ttl time.Duration, now time.Time) string {
	if why := kept(&rs[i], ttl, now); why != "" {
		return why
	}
	for j := range rs {
		if j == i {
			continue
		}
		switch at.of(rs[i].Key, rs[j].Key) {
		case holdsSecond:
			return rs[j].ID + " lies in it and goes first"
		case samePlace, liesInSecond:
			if why := kept(&rs[j], ttl, now); why != "" {
				return rs[j].ID + " is around it: " + why
			}
		}
	}
	return ""
}

// kept says what keeps the entry by itself, "" when it has been free for ttl.
func kept(r *Resource, ttl time.Duration, now time.Time) string {
	switch {
	case r.Reservation != nil:
		return "being removed"
	case len(r.Unsure) > 0: // before "in use": an unsure holder is a holder too
		return "cannot tell whether " + strings.Join(r.Unsure, ", ") + " still uses it"
	case len(r.Holders) > 0:
		return "in use by " + strings.Join(r.Holders, ", ")
	case r.Creator == "":
		return "nobody is known to have made it"
	case r.Blocked != "":
		return r.Blocked
	case now.Before(r.LastUsed.Add(ttl)):
		return "used less than " + ttl.String() + " ago"
	}
	return ""
}

func find(rs []Resource, id string) int {
	return slices.IndexFunc(rs, func(r Resource) bool { return r.ID == id })
}

func with(hs []string, h string) []string {
	if slices.Contains(hs, h) {
		return hs
	}
	return append(hs, h)
}

// storable refuses an identity that the file cannot hold: JSON writes a byte that is no UTF-8
// as U+FFFD, which may be the name of something else.
func storable(ids ...string) error {
	for _, id := range ids {
		if !utf8.ValidString(id) {
			return fmt.Errorf("%q is not valid UTF-8", id)
		}
	}
	return nil
}
