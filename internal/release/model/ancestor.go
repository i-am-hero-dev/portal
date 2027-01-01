package model

import "maps"

// CommonAncestor is the newest commit that a and b are both built on, "" when
// there are several or when the commits after base cannot tell. Lines that were
// merged into each other have several: what a merge of them changed then depends
// on the one that is looked at.
func CommonAncestor(commits []Commit, base, a, b string) string {
	bySHA := make(map[string]*Commit, len(commits))
	for i := range commits {
		bySHA[commits[i].SHA] = &commits[i]
	}
	inA, outA := builtOn(bySHA, base, a)
	inB, outB := builtOn(bySHA, base, b)
	// tops are the common commits that no other common one is built on. Every
	// commit outside is on production, so production is built on it.
	tops := map[string]bool{}
	switch {
	case outA[base] || maps.Equal(outA, outB):
		maps.Copy(tops, outB)
	case outB[base]:
		maps.Copy(tops, outA)
	default:
		return ""
	}
	for sha := range inA {
		if inB[sha] {
			tops[sha] = true
		}
	}
	for sha := range tops {
		if bySHA[sha] == nil {
			continue
		}
		in, out := builtOn(bySHA, base, sha)
		for other := range tops {
			if other != sha && (in[other] || out[other] || (out[base] && bySHA[other] == nil)) {
				delete(tops, other)
			}
		}
	}
	if len(tops) != 1 {
		return ""
	}
	for sha := range tops {
		return sha
	}
	return ""
}

// builtOn splits sha and all it is built on into the commits after base and the
// first ones that are not. When base is among those, the others are part of it.
func builtOn(bySHA map[string]*Commit, base, sha string) (in, out map[string]bool) {
	in, out = map[string]bool{}, map[string]bool{}
	next := []string{sha}
	for len(next) > 0 {
		at := next[len(next)-1]
		next = next[:len(next)-1]
		c := bySHA[at]
		if c == nil {
			out[at] = true
			continue
		}
		if !in[at] {
			in[at] = true
			next = append(next, c.Parents...)
		}
	}
	if out[base] {
		out = map[string]bool{base: true}
	}
	return in, out
}
