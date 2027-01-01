package service

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/errx"
)

// Limits of a project's required check names (HERO-263). GitHub's own limit
// for a check run name is 100 characters.
const (
	maxRequiredChecks   = 20
	maxRequiredCheckLen = 100
)

// ParseRequiredChecks reads the comma separated check names of the defaults
// form: trimmed, de-duplicated, in order. A name with control characters, one
// over GitHub's length limit or too many names is refused.
func ParseRequiredChecks(raw string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, name := range strings.Split(raw, ",") {
		name = strings.TrimSpace(name)
		switch {
		case name == "" || seen[name]:
			continue
		case utf8.RuneCountInString(name) > maxRequiredCheckLen:
			return nil, errx.Validation("a check name is over 100 characters")
		case strings.IndexFunc(name, unicode.IsControl) >= 0:
			return nil, errx.Validation("a check name has control characters")
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) > maxRequiredChecks {
		return nil, errx.Validation("at most 20 required checks")
	}
	return out, nil
}

// RequiredChecks returns the project's required check names, nil when none
// are set. The auto-merge gate reads it on every decision.
func (d *RunDefaults) RequiredChecks(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	row, err := d.store.ForProject(ctx, projectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.RequiredChecks, nil
}
