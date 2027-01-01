// Package model — tag.go defines task tags. A tag is a key with an optional
// value: "home" alone works as a GTD context (@home), "client:acme" or
// "energy:low" carry a value. Keys are normalised so filtering is exact.
package model

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"iamhero.dev/pkg/errx"
)

// MaxTagsPerTask caps the embedded tags array so a task document stays small.
const MaxTagsPerTask = 32

// MaxTagValueLen caps a tag value; values are labels, not free text.
const MaxTagValueLen = 100

// tagKeyRe allows lowercase letters, digits and . _ -, plus "/" between levels for nested tags: "errands/hardware" is a
// child of "errands". At most four levels keep the sidebar readable.
var tagKeyRe = regexp.MustCompile(`^[a-z0-9_.-]{1,32}(/[a-z0-9_.-]{1,32}){0,3}$`)

// TagSeparator splits a nested tag key into levels.
const TagSeparator = "/"

// TagPair is one tag on a task. Keys are unique per task.
type TagPair struct {
	Key   string `bson:"key"             json:"key"`
	Value string `bson:"value,omitempty" json:"value,omitempty"`
}

// NewTagPair normalises and validates a tag. The key is lowercased and
// trimmed (a leading "@" is dropped, so "@Home" becomes "home").
func NewTagPair(key, value string) (TagPair, error) {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.TrimPrefix(k, "@")
	if !tagKeyRe.MatchString(k) {
		return TagPair{}, errx.Validation("tag key must be 1-32 chars of a-z, 0-9, '.', '_' or '-' per level, up to 4 levels joined by '/'")
	}
	v := strings.TrimSpace(value)
	if utf8.RuneCountInString(v) > MaxTagValueLen {
		return TagPair{}, errx.Validation("tag value must be 100 characters or less")
	}
	return TagPair{Key: k, Value: v}, nil
}

// TagWithin reports whether key is want itself or nested under it, so a
// filter on "errands" also matches "errands/hardware" (but not "errandsx").
func TagWithin(key, want string) bool {
	return key == want || strings.HasPrefix(key, want+TagSeparator)
}

// TagLineage returns the key and all its ancestors, nearest last:
// "a/b/c" -> ["a", "a/b", "a/b/c"].
func TagLineage(key string) []string {
	parts := strings.Split(key, TagSeparator)
	out := make([]string, len(parts))
	for i := range parts {
		out[i] = strings.Join(parts[:i+1], TagSeparator)
	}
	return out
}

// MaxTagHistory bounds the tag change log kept on a task (newest kept).
const MaxTagHistory = 50

// TagChange is one entry of a task's tag log, shown in the Activity tab.
type TagChange struct {
	Key   string `bson:"key"             json:"key"`
	Value string `bson:"value,omitempty" json:"value,omitempty"`
	// Removed: the tag was taken off; otherwise it was added or changed.
	Removed bool `bson:"removed,omitempty" json:"removed,omitempty"`
	// By is the actor's display name (agent token name or "you").
	By string `bson:"by" json:"by"`
	// ByID is the person who did it, empty for an agent, the system and older entries. It is
	// only for naming them to other readers: trust is decided from By.
	ByID string    `bson:"byID,omitempty"  json:"byID,omitempty"`
	At time.Time `bson:"at"              json:"at"`
}

// ParseTagRef reads a tag filter: "key" (any value, nested keys included)
// or "key:value" (that value only, e.g. person:anna).
func ParseTagRef(raw string) (TagPair, error) {
	k, v, _ := strings.Cut(raw, ":")
	return NewTagPair(k, v)
}

// HasTag reports whether tags match ref: the key (or a nested key under
// it), and when ref has a value, that value too (case-insensitive, so
// person:Anna finds person:anna).
func HasTag(tags []TagPair, ref TagPair) bool {
	for _, t := range tags {
		if TagWithin(t.Key, ref.Key) && (ref.Value == "" || strings.EqualFold(t.Value, ref.Value)) {
			return true
		}
	}
	return false
}
