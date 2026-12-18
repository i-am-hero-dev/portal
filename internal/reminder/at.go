package reminder

import (
	"strings"
	"time"
)

// ParseAt reads the "at" field of a one-time reminder: RFC 3339 with a zone
// (the pages convert the owner's local time before sending). Empty means no
// time. The result is UTC, the only zone reminders are stored in.
func ParseAt(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil //nolint:nilnil // empty = "no time given", not an error
	}
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, ErrAtFormat
	}
	at = at.UTC()
	return &at, nil
}
