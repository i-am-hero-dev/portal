// Package secretmark finds a credential in text without keeping the
// credential. A Mark is a salted hash and a length: it can be stored next to
// the data it protects and still masks the value after every process that knew
// it is gone.
package secretmark

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Masked replaces every value found.
const Masked = "[REDACTED]"

// minLen keeps a short value from masking ordinary words, and its hash from
// being guessed.
const minLen = 8

// saltLen is fixed so that hashing needs no allocation per position.
const saltLen = 16

// Mark recognises one value.
type Mark struct {
	Len  int    `bson:"len" json:"len"`
	Salt []byte `bson:"salt" json:"salt"`
	Sum  []byte `bson:"sum" json:"sum"`
	// Base and Check are a cheap test that rules out almost every place before
	// it is hashed: 16 bits of a checksum with a random base. Base 0 is a mark
	// from before the test existed; every place is hashed for it.
	Base  int64 `bson:"base,omitempty" json:"base,omitempty"`
	Check int64 `bson:"check,omitempty" json:"check,omitempty"`
}

// New marks the given values. Empty and short ones are left out.
func New(values ...string) ([]Mark, error) { return Extend(nil, values...) }

// Extend returns marks with the given values added, each value once. Marks
// made this way share their base, so Mask reads the text once per length of
// value, however many marks there are.
func Extend(marks []Mark, values ...string) ([]Mark, error) {
	out := slices.Clone(marks)
	var base int64
	for i := range marks {
		base = max(base, marks[i].Base)
	}
	if base == 0 {
		n, err := rand.Int(rand.Reader, big.NewInt(prime-256))
		if err != nil {
			return nil, fmt.Errorf("base: %w", err)
		}
		base = n.Int64() + 256
	}
	for _, v := range values {
		if len(v) < minLen || slices.ContainsFunc(out, func(m Mark) bool { return m.is(v) }) {
			continue
		}
		m := Mark{Len: len(v), Salt: make([]byte, saltLen), Base: base}
		if _, err := rand.Read(m.Salt); err != nil {
			return nil, fmt.Errorf("salt: %w", err)
		}
		m.Sum = m.hash(v)
		r := newRolling(m.Len, base)
		for i := range len(v) {
			r.add(v, i, 0)
		}
		m.Check = int64(r.check())
		out = append(out, m)
	}
	return out, nil
}

func (m *Mark) hash(v string) []byte {
	sum := sha256.Sum256(append(slices.Clone(m.Salt), v...))
	return sum[:]
}

func (m *Mark) is(v string) bool {
	return len(v) == m.Len && len(m.Salt) == saltLen && bytes.Equal(m.hash(v), m.Sum)
}

// Mask replaces every marked value in s.
func Mask(s string, marks []Mark) string {
	done := make([]bool, len(marks))
	for i := range marks {
		if done[i] {
			continue
		}
		// The marks one pass can look for together.
		var group []*Mark
		for j := i; j < len(marks); j++ {
			if marks[j].Len == marks[i].Len && marks[j].Base == marks[i].Base {
				group, done[j] = append(group, &marks[j]), true
			}
		}
		s = maskGroup(s, group)
	}
	return s
}

// maskGroup looks for marks of one length and base.
func maskGroup(s string, group []*Mark) string {
	n, base := group[0].Len, group[0].Base
	if n < minLen || len(s) < n {
		return s
	}
	var maybe [1 << 13]byte // one bit per checksum
	for _, m := range group {
		maybe[m.Check>>3&(1<<13-1)] |= 1 << (m.Check & 7)
	}
	var roll *rolling
	if base != 0 {
		roll = newRolling(n, base)
	}
	var out strings.Builder
	kept := 0 // s[:kept] is already in out
	word := 0 // start of the current run of credential characters
	for i := 0; i < len(s); i++ {
		// Credentials are one word, so prose costs no hashing at all.
		if c := s[i]; c <= ' ' || c == '"' || c == '\\' || c >= 0x7f {
			word = i + 1
			roll.reset()
			continue
		}
		roll.add(s, i, word)
		start := i + 1 - n
		if start < word {
			continue
		}
		if roll != nil {
			if c := roll.check(); maybe[c>>3]&(1<<(c&7)) == 0 {
				continue
			}
		}
		if slices.ContainsFunc(group, func(m *Mark) bool { return m.is(s[start : i+1]) }) {
			out.WriteString(s[kept:start])
			out.WriteString(Masked)
			kept, word = i+1, i+1
			roll.reset()
		}
	}
	if kept == 0 {
		return s
	}
	out.WriteString(s[kept:])
	return out.String()
}

// MaskJSON masks a JSON document. It is decoded first: an escaped character
// would otherwise hide a value that the reader sees in full.
func MaskJSON(raw []byte, marks []Mark) ([]byte, error) {
	if len(marks) == 0 {
		return raw, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	var plain bytes.Buffer
	enc := json.NewEncoder(&plain)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return []byte(strings.TrimSpace(Mask(plain.String(), marks))), nil
}
