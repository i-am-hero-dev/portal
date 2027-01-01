package secretmark

// prime keeps the product of two residues within 64 bits.
const prime = 1<<31 - 1

// rolling is the checksum of the last n bytes of a word, updated in constant
// time per byte (Rabin-Karp). A nil one does nothing.
type rolling struct {
	n         int
	base, sum uint64
	leave     [256]uint64 // what a byte that leaves the window takes away
}

func newRolling(n int, base int64) *rolling {
	r := &rolling{n: n, base: uint64(base) % prime} //nolint:gosec // base is in [256, prime)
	power := uint64(1)
	for range n {
		power = power * r.base % prime
	}
	for c := range r.leave {
		r.leave[c] = prime - uint64(c)*power%prime //nolint:gosec // c is a byte
	}
	return r
}

// add takes s[i] in; word is where the current word starts.
func (r *rolling) add(s string, i, word int) {
	if r == nil {
		return
	}
	sum := r.sum*r.base + uint64(s[i])
	if i-r.n >= word {
		sum += r.leave[s[i-r.n]]
	}
	r.sum = sum % prime
}

func (r *rolling) reset() {
	if r != nil {
		r.sum = 0
	}
}

func (r *rolling) check() uint64 { return r.sum & 0xffff }
