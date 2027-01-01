// Package model holds what the release candidate is computed from: the commits
// of the default branch that are not on production yet, and the marks people
// put on them.
package model

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MaxCommits is how many commits after production are kept. A project with
// more gets no candidate: an answer from a part of them could be wrong.
const MaxCommits = 500

// MaxChecked is how many of the newest heads of the branch have their checks
// asked for on every read; each costs a GitHub request.
const MaxChecked = 50

// MaxCheckedOlder is how many of the heads before those one read asks for, the
// ones asked for longest ago first. The next read goes on with the rest. A commit
// with a CheckNote does not count.
const MaxCheckedOlder = 50

// MaxCheckNotes is how many commits with a finished check are remembered.
const MaxCheckNotes = 500

// MaxMerges is how many merge commits one read looks into, the oldest first;
// each costs up to seven GitHub requests. The next read goes on with the rest.
const MaxMerges = 15

// MaxTexts is how many commits one read asks the changed files of, the oldest
// first; each costs a GitHub request. The next read goes on with the rest.
const MaxTexts = 100

// MaxShipped is how many commits before production are known as live.
const MaxShipped = 300

// Where the required checks of a commit must have succeeded.
const (
	// ChecksFromMain: at the commit of the branch itself.
	ChecksFromMain = "main"
	// ChecksFromPull: at the last commit of the pull request that made it; one that
	// was pushed straight to the branch still needs its own.
	ChecksFromPull = "pull_request"
)

// MaxHeads is how many heads of the branch are remembered.
const MaxHeads = 500

// Line is one project's default branch from production to its head, as GitHub
// reported it at ReadAt. One document per (tenant, project).
type Line struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Repo      string        `bson:"repo"` // owner/name, lower-case
	// Production is the commit the last deploy marker named, "" before the
	// first one.
	Production   string    `bson:"production,omitempty"`
	ProductionAt time.Time `bson:"productionAt,omitempty"`
	// Checks are the check names that must have succeeded at a commit of main
	// before it ships. They are not the ones auto-merge waits for on a pull
	// request: the full tests may run on main only.
	Checks []string `bson:"checks,omitempty"`
	// ChecksFrom says where they must have succeeded, "" is ChecksFromMain.
	ChecksFrom string `bson:"checksFrom,omitempty"`
	// ChecksAddedAt is when a name was last added to Checks.
	ChecksAddedAt time.Time `bson:"checksAddedAt,omitempty"`
	// Base is the production commit that Commits were read for. While it
	// differs from Production the commits are being read again.
	Base   string `bson:"base,omitempty"`
	Branch string `bson:"branch,omitempty"`
	Head   string `bson:"head,omitempty"`
	// Heads are the commits the branch was seen to point at, by a push or a
	// read. Only they were ever tested and used as the branch: what a merge the
	// wrong way round or a push of several commits brought in was not.
	Heads []string `bson:"heads,omitempty"`
	// Shipped are the newest commits that ShippedIn is built on, as GitHub listed
	// them. Only while ShippedIn is Production do they say what is live.
	Shipped   []string `bson:"shipped,omitempty"`
	ShippedIn string   `bson:"shippedIn,omitempty"`
	// CheckNotes are the commits of which GitHub told that a required check
	// finished, one per commit with the last time: it is asked for its checks again.
	CheckNotes []CheckNote `bson:"checkNotes,omitempty"`
	// NotesLostAt is the time of the newest note that was dropped for want of
	// room. Its commit is not known any more, so no checks as old count.
	NotesLostAt time.Time `bson:"notesLostAt,omitempty"`
	// OffBranch: the head of the branch is not built on production, so nothing
	// on it can follow production.
	OffBranch bool `bson:"offBranch,omitempty"`
	// Total is how many commits there are after production. Commits is empty
	// when it is over MaxCommits.
	Total   int       `bson:"total"`
	Commits []Commit  `bson:"commits,omitempty"` // parents before children
	ReadAt  time.Time `bson:"readAt,omitempty"`
	// Problem is why the last read failed, "" when it did not.
	Problem string `bson:"problem,omitempty"`
}

// Commit is one commit after production.
type Commit struct {
	SHA     string    `bson:"sha"`
	Title   string    `bson:"title"`
	URL     string    `bson:"url,omitempty"`
	At      time.Time `bson:"at"`
	Parents []string  `bson:"parents,omitempty"`
	// Keys are the project's tasks the title names, or the rest of the message
	// when the title names none.
	Keys []string `bson:"keys,omitempty"`
	// OnBranch: the commit is on the first-parent line of the head and contains
	// production, and the commits before it in the list are exactly what it is
	// built on.
	OnBranch bool `bson:"onBranch,omitempty"`
	// MergeRead: the commit is a merge and CleanMerge says whether it only
	// brings its parents together. A commit never changes, so it is read once.
	MergeRead  bool `bson:"mergeRead,omitempty"`
	CleanMerge bool `bson:"cleanMerge,omitempty"`
	// FilesRead: TextOnly says whether the commit changes nothing but texts (see
	// TextOnly). A commit never changes, so it is read once; a merge never is.
	FilesRead bool `bson:"filesRead,omitempty"`
	TextOnly  bool `bson:"textOnly,omitempty"`
	// NotInDeploy names the parts of the product that the commit changes when the
	// deploy ships none of it, by the list of the repo that DeployPaths names (see
	// DeployPathsID). It is judged again when the list changes.
	NotInDeploy string `bson:"notInDeploy,omitempty"`
	DeployPaths string `bson:"deployPaths,omitempty"`
	// CodeRead: HasCode says whether a file with code was seen in the commit.
	// Neither TextOnly nor HasCode: it changes nothing, or GitHub cut the list and
	// the rest has only texts. Not set on a commit read before this was kept.
	CodeRead bool `bson:"codeRead,omitempty"`
	HasCode  bool `bson:"hasCode,omitempty"`
	// ChecksRead is false until GitHub answered with the checks. ChecksAt is when it was
	// asked for what is stored, ChecksTried when it was asked last and did not answer.
	ChecksRead  bool      `bson:"checksRead,omitempty"`
	ChecksAt    time.Time `bson:"checksAt,omitempty"`
	ChecksTried time.Time `bson:"checksTried,omitempty"`
	Checks      []Check   `bson:"checks,omitempty"`
	// ChecksOf is the commit that Checks are of: the last one of the pull request that
	// made this commit. "" = this commit itself.
	ChecksOf string `bson:"checksOf,omitempty"`
}

// ChecksAsked is when GitHub was asked last for the checks, answered or not.
func (c *Commit) ChecksAsked() time.Time {
	if c.ChecksTried.After(c.ChecksAt) {
		return c.ChecksTried
	}
	return c.ChecksAt
}

// CheckNote says that a required check finished at a commit.
type CheckNote struct {
	SHA string    `bson:"sha"`
	At  time.Time `bson:"at"`
}

// CheckedSince reports whether a required check of c finished at or after the
// moment its stored checks were asked for.
func (l *Line) CheckedSince(c *Commit) bool {
	return slices.ContainsFunc(l.CheckNotes, func(n CheckNote) bool { return (n.SHA == c.SHA || n.SHA == c.ChecksOf) && !n.At.Before(c.ChecksAt) })
}

// RequiredSince reports whether a check became required at or after the moment
// the stored checks of c were asked for. A run of it that finished before that
// left no CheckNote.
func (l *Line) RequiredSince(c *Commit) bool {
	return !l.ChecksAddedAt.IsZero() && !l.ChecksAddedAt.Before(c.ChecksAt)
}

// NotesLostSince reports whether a note about c may have been dropped at or after
// the moment its stored checks were asked for.
func (l *Line) NotesLostSince(c *Commit) bool {
	return !l.NotesLostAt.IsZero() && !l.NotesLostAt.Before(c.ChecksAt)
}

// ShipsNothing reports whether a deploy of the commit changes nothing that runs.
func (c *Commit) ShipsNothing() bool { return c.TextOnly || c.NotInDeploy != "" }

// ShortSHA is the first 8 digits.
func (c *Commit) ShortSHA() string { return c.SHA[:min(8, len(c.SHA))] }

// Check is a check run of a trusted app at a commit.
type Check struct {
	Name       string `bson:"name"`
	Status     string `bson:"status"`               // queued, in_progress, completed
	Conclusion string `bson:"conclusion,omitempty"` // success, failure, ... once completed
	// ID grows with every run, 0 when it is not known.
	ID int64 `bson:"id,omitempty"`
}

// WasHead reports whether the branch was seen to point at the commit.
func (l *Line) WasHead(sha string) bool { return slices.Contains(l.Heads, sha) }

// SHAs are the ids of all commits.
func (l *Line) SHAs() []string {
	out := make([]string, 0, len(l.Commits))
	for i := range l.Commits {
		out = append(out, l.Commits[i].SHA)
	}
	return out
}

// Find is the position of the commit whose sha starts with sha (7 digits or
// more), -1 when there is none or more than one.
func (l *Line) Find(sha string) int {
	sha = strings.ToLower(sha)
	if len(sha) < 7 {
		return -1
	}
	at := -1
	for i := range l.Commits {
		if strings.HasPrefix(l.Commits[i].SHA, sha) {
			if at >= 0 {
				return -1
			}
			at = i
		}
	}
	return at
}
