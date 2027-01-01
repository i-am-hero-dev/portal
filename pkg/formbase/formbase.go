// Package formbase lets an edit form write only what the person changed. The
// form carries, next to each field, a short token of the value it was opened
// with; on save a field that nobody touched is left out, and one that somebody
// else changed meanwhile is reported instead of being overwritten.
package formbase

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Field is one field of a form: its value now, or in Bases the hidden input
// that carries the token.
type Field struct{ Name, Value string }

// Name is the hidden input that carries the token of a field.
func Name(field string) string { return "base-" + field }

// Token is a short stand-in for a value. A browser sends line breaks as CRLF
// and the services trim, so neither makes a difference.
func Token(value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))))
	return hex.EncodeToString(sum[:8])
}

// Bases returns the hidden inputs for a form that is opened with fields.
func Bases(fields []Field) []Field {
	out := make([]Field, len(fields))
	for i, f := range fields {
		out[i] = Field{Name: Name(f.Name), Value: Token(f.Value)}
	}
	return out
}

// Changed compares what a form sent with fields, the values as they are now.
// sent returns the value of an input and whether the form had it. changed holds
// the fields to write: one that is not in the form stays out, one sent without
// its base counts as changed. conflict names the first field that both sides
// changed, "" when there is none.
func Changed(fields []Field, sent func(name string) (string, bool)) (changed map[string]*string, conflict string) {
	changed = map[string]*string{}
	for _, f := range fields {
		v, ok := sent(f.Name)
		if !ok {
			continue
		}
		base, _ := sent(Name(f.Name))
		mine, now := Token(v), Token(f.Value)
		if mine == base || mine == now {
			continue
		}
		if base != "" && base != now {
			return nil, f.Name
		}
		changed[f.Name] = &v
	}
	return changed, ""
}
