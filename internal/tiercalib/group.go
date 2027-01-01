package tiercalib

import (
	"errors"
	"net/url"
	"strings"
)

// Group names one number of the report, so that the number can link to the
// list of the tasks behind it. Kind, A and B are what the number is: see
// Kinds below. A Group comes from a URL, so Parse validates it.
type Group struct{ Kind, A, B string }

// Kinds of group.
const (
	KindCoverage = "cov"    // A: done | decided | neutral | unknown
	KindAgree    = "agree"  // A: predicted tier, B: exact | contains | miss
	KindTotal    = "total"  // B: exact | contains | miss | all (all predicted)
	KindNoPred   = "nopred" // decided tasks that had no prediction
	KindOwner    = "owner"  // A: from Ref, B: to Ref (see EncodeRef)
	KindSplit    = "split"  // A: accepted | refused | waiting | replaced
	KindLabel    = "label"  // A: labelled tier, B: agree | other
)

var errBadGroup = errors.New("unknown group")

// Query is the group as URL query parameters.
func (g Group) Query() string {
	v := url.Values{"k": {g.Kind}}
	if g.A != "" {
		v.Set("a", g.A)
	}
	if g.B != "" {
		v.Set("b", g.B)
	}
	return v.Encode()
}

// ParseGroup reads a group from query values and refuses anything that is
// not one of the kinds above with a valid shape.
func ParseGroup(kind, a, b string) (Group, error) {
	g := Group{Kind: kind, A: a, B: b}
	in := func(s string, set ...string) bool {
		for _, x := range set {
			if s == x {
				return true
			}
		}
		return false
	}
	ok := false
	switch kind {
	case KindCoverage:
		ok = in(a, "done", "decided", "neutral", "unknown") && b == ""
	case KindAgree:
		ok = a != "" && in(b, "exact", "contains", "miss")
	case KindTotal:
		ok = a == "" && in(b, "exact", "contains", "miss", "all")
	case KindNoPred:
		ok = a == "" && b == ""
	case KindOwner:
		_, e1 := DecodeRef(a)
		_, e2 := DecodeRef(b)
		ok = e1 == nil && e2 == nil
	case KindSplit:
		ok = in(a, "accepted", "refused", "waiting", "replaced") && b == ""
	case KindLabel:
		ok = a != "" && in(b, "agree", "other")
	}
	if !ok {
		return Group{}, errBadGroup
	}
	return g, nil
}

// EncodeRef writes a Ref for a URL: "none", "cleared" or "tier:<name>".
func EncodeRef(r Ref) string {
	if r.Kind == RefTier {
		return "tier:" + r.Name
	}
	return string(r.Kind)
}

// DecodeRef is the inverse of EncodeRef.
func DecodeRef(s string) (Ref, error) {
	switch {
	case s == string(RefNone):
		return Ref{Kind: RefNone}, nil
	case s == string(RefCleared):
		return Ref{Kind: RefCleared}, nil
	case strings.HasPrefix(s, "tier:") && len(s) > len("tier:"):
		return Ref{Kind: RefTier, Name: s[len("tier:"):]}, nil
	}
	return Ref{}, errBadGroup
}

// Label is a Ref as words: the tier name in quotes would be noise, so a tier
// is its name, and the other two are marked so they cannot be mistaken for a
// tier of the same name.
func (r Ref) Label() string {
	switch r.Kind {
	case RefNone:
		return "no tier"
	case RefCleared:
		return "cleared"
	}
	return r.Name
}

// Title is what the list of a group is called.
func (g Group) Title() string {
	switch g.Kind {
	case KindCoverage:
		return map[string]string{"done": "done tasks", "decided": "decided by paths", "neutral": "neutral: the diff qualified for no tier by its paths", "unknown": "unknown: diff unavailable or never read"}[g.A]
	case KindAgree:
		return "predicted " + g.A + ": " + g.B
	case KindTotal:
		if g.B == "all" {
			return "all predicted tasks the diff decided"
		}
		return "all predicted: " + g.B
	case KindNoPred:
		return "decided by paths, with no prediction"
	case KindOwner:
		f, _ := DecodeRef(g.A)
		t, _ := DecodeRef(g.B)
		return "you changed " + f.Label() + " to " + t.Label()
	case KindSplit:
		return "split proposals: " + g.A
	case KindLabel:
		return "labelled " + g.A + ": " + g.B
	}
	return ""
}
