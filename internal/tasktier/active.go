package tasktier

import (
	"errors"
	"time"
)

// Source says which level of the four is in force for a project.
type Source string

// The levels, plus SourceUnavailable: the project's default repo has a
// tier.yaml that was never readable as a valid file, or was not read yet, so
// nothing is in force.
const (
	SourceUser        Source = "user"
	SourceProject     Source = "project"
	SourceRepo        Source = "repo"
	SourceUnavailable Source = "unavailable"
)

// Level is one level as the project page lists it: whether it holds a set
// and its version, so a reader sees what the active one replaced.
type Level struct {
	Source  Source `json:"source"`
	Present bool   `json:"present"`
	Version string `json:"version,omitempty"`
}

// Active is what the resolver returns for a project: exactly one set in
// force (or none, when unavailable), where it came from, and a version.
type Active struct {
	// Set is the tiers in force; nil when Source is SourceUnavailable.
	Set     Set    `json:"set,omitempty"`
	Source  Source `json:"source"`
	Version string `json:"version,omitempty"`
	// Repo and SHA name the file read, for SourceRepo.
	Repo string `json:"repo,omitempty"`
	SHA  string `json:"sha,omitempty"`
	// Stale: the repo file could not be read just now (or is invalid), so Set
	// is its last valid read, made at ReadAt.
	Stale  bool      `json:"stale,omitempty"`
	ReadAt time.Time `json:"readAt,omitempty"`
	// Reading: the repo file was never read, the waiter is about to. Source is
	// then SourceUnavailable: what the file says is not known.
	Reading bool `json:"reading,omitempty"`
	// Behind: the default branch was pushed at PushedAt and that push is not
	// read yet. The set in force is the one before it; the gates wait.
	Behind   bool      `json:"behind,omitempty"`
	PushedAt time.Time `json:"-"`
	// Issues lists what is wrong with the repo file; Problem is a read error.
	Issues  []Issue `json:"issues,omitempty"`
	Problem string  `json:"problem,omitempty"`
	// Gates is the project's "tier gates" switch (stored, not yet enforced).
	Gates  bool    `json:"gates"`
	Levels []Level `json:"levels"`
}

// Label is the source as one short line: "user", "project",
// "repo owner/name@1a2b3c4".
func (a *Active) Label() string {
	if a.Source == SourceUnavailable && a.Repo != "" {
		return "repo " + a.Repo // the file that has no valid read
	}
	if a.Source != SourceRepo {
		return string(a.Source)
	}
	sha := a.SHA
	if len(sha) > 7 {
		sha = sha[:7]
	}
	return "repo " + a.Repo + "@" + sha
}

// ErrFileNotRead: the repo's tier file was never read (Active.Reading), or not since the last push while gates are on. It
// passes by itself: background work returns it, and Temporal tries again.
var ErrFileNotRead = errors.New("the repo's tier file is not read yet")

// Explain says in one plain sentence what is in force and why, for the
// project page.
func (a *Active) Explain() string {
	switch {
	case a.Reading:
		return "The tier.yaml of the default repo is being read for the first time; until then no tier set is in force."
	case a.Source == SourceUnavailable && len(a.Issues) > 0:
		return "No tier set is in force: the tier.yaml in the default repo has never been valid, and the user's and project's sets are replaced by the repo file."
	case a.Source == SourceUnavailable:
		return "No tier set is in force: the default repo's tier.yaml could not be read, and there is no earlier valid read."
	case a.Stale && len(a.Issues) > 0:
		return "The tier.yaml in the default repo is invalid now; the last valid read is in force."
	case a.Stale:
		return "The default repo could not be read; the last valid read of its tier.yaml is in force."
	}
	switch a.Source {
	case SourceRepo:
		return "Read from .iamhero/tier.yaml on the default branch of the default repo; it replaces the project's and the user's sets."
	case SourceProject:
		return "This project's own set; it replaces the user's set."
	}
	return "Your set from settings."
}
