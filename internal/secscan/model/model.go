// Package model holds the security scan of a project and its findings.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// MaxDays is the longest interval between two scans.
const MaxDays = 90

// Scan is the setting of a project and where its reading stands.
type Scan struct {
	ProjectID bson.ObjectID `bson:"projectID"`
	TenantID  string        `bson:"tenantID"`
	// EveryDays is the interval; 0 = off.
	EveryDays int `bson:"everyDays"`
	// Version counts the changes of the interval. Scans do not change it.
	Version int `bson:"version"`
	// Offs counts how often it was turned off. A scan that began before the last time
	// moves no checkpoint and stores no result.
	Offs  int          `bson:"offs"`
	Repos []Checkpoint `bson:"repos,omitempty"`
	Last  *Result      `bson:"last,omitempty"`
	// IDKey is the sealed key of the ids of paths (Finding.PathID). It is made once and
	// stays the same when the encryption key changes, or a line that is read again would
	// be a new finding.
	IDKey string `bson:"idKey,omitempty"`

	// Models: a model reads the new commits too. It has its own count of how often it was
	// turned off, and its own checkpoints.
	Models    bool         `bson:"models,omitempty"`
	ReadOffs  int          `bson:"readOffs,omitempty"`
	ReadRepos []Checkpoint `bson:"readRepos,omitempty"`
}

// Checkpoint is the commit up to which a repo was read in full.
type Checkpoint struct {
	Repo string `bson:"repo"`
	SHA  string `bson:"sha"`
}

// Result is how a scan ended.
type Result struct {
	StartedAt time.Time `bson:"startedAt"`
	Offs      int       `bson:"-"` // Scan.Offs when it began
	EndedAt   time.Time `bson:"endedAt"`
	Repos     int       `bson:"repos"`
	Commits   int       `bson:"commits"`
	Found     int       `bson:"found"`
	Problems  []Problem `bson:"problems,omitempty"`
	// Read is nil when no model was to read.
	Read *ReadResult `bson:"read,omitempty"`
}

// Problem is why a repo was not read in full. Its checkpoint stayed.
type Problem struct {
	Repo string `bson:"repo"`
	Why  string `bson:"why"`
	// From and Head are set when reading again gives the same: only a person can
	// then let the scan go on after Head.
	From string `bson:"from,omitempty"`
	Head string `bson:"head,omitempty"`
	// Passed: a person looked at these commits and let the scan go on.
	Passed bool `bson:"passed,omitempty"`
}

// Lasting says that reading these commits again gives the same.
func (p *Problem) Lasting() bool { return p.From != "" && p.Head != "" }

// On says whether the project is scanned.
func (s *Scan) On() bool { return s.EveryDays > 0 }

// Checkpoint returns the commit up to which repo was read; empty = never read.
func (s *Scan) Checkpoint(repo string) string { return at(s.Repos, repo) }

func at(all []Checkpoint, repo string) string {
	for i := range all {
		if all[i].Repo == repo {
			return all[i].SHA
		}
	}
	return ""
}

// Passable says whether a person may let the scan go on after the commits of p. Not
// when the repo stands elsewhere by now: somebody passed an earlier problem while the
// scan that found this one was running, and the next scan reads what is left.
func (s *Scan) Passable(p *Problem) bool {
	return s.On() && p.Lasting() && !p.Passed && s.Checkpoint(p.Repo) == p.From
}

// Next is when the next scan is due; it may be in the past.
func (s *Scan) Next() time.Time {
	if s.Last == nil {
		return time.Time{}
	}
	return s.Last.StartedAt.AddDate(0, 0, s.EveryDays)
}

// Due says whether a scan should start now.
func (s *Scan) Due(now time.Time) bool { return s.On() && !s.Next().After(now) }

// Finding is a line that a rule or a model found. It says where the line is and never what it
// says: the line may be a secret.
type Finding struct {
	ID        bson.ObjectID `bson:"_id"`
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Repo      string        `bson:"repo"`
	SHA       string        `bson:"sha"`
	Rule      string        `bson:"rule"`
	Path      string        `bson:"path"` // as it is shown: a secret in it is hidden
	Line      int           `bson:"line"`
	// PathID tells files apart whose names are hidden. It is made with Scan.IDKey,
	// which cannot be opened with the database alone, so nobody can try names against it.
	PathID  string    `bson:"pathID"`
	FoundAt time.Time `bson:"foundAt"`
	// Model and Note are set when a model found it: which one, and its sentence.
	Model string `bson:"model,omitempty"`
	Note  string `bson:"note,omitempty"`
	// Waits: the finding waits for its task; set when it is stored, cleared when the
	// task is known (TaskKey). Findings from before tasks were made have no mark.
	Waits   bool   `bson:"waits,omitempty"`
	TaskKey string `bson:"taskKey,omitempty"`
	// TriedAt: making its task failed then; one place of each sweep is kept for such a finding.
	TriedAt *time.Time `bson:"triedAt,omitempty"`
	// Hold is where the finding stands with holding its commit, one of Hold*. Empty: it
	// never holds, as a finding from before holds were made.
	Hold string `bson:"hold,omitempty"`
	// HoldID is the mark of a finding that is held, also after somebody cleared it.
	HoldID *bson.ObjectID `bson:"holdID,omitempty"`
	// HoldLookAt orders the two queues of the holds: the last look, at first FoundAt.
	HoldLookAt *time.Time `bson:"holdLookAt,omitempty"`
	// Told: its task has the comment on how the hold ended, or never will get one.
	Told bool `bson:"told,omitempty"`
	// TellTriedAt: telling failed then; it goes behind the others.
	TellTriedAt *time.Time `bson:"tellTriedAt,omitempty"`
}

// The states of Finding.Hold: pending, then holding and held, or live, or unknown.
const (
	HoldPending = "pending" // not judged yet
	HoldHolding = "holding" // decided to hold; the mark may or may not be there
	Held        = "held"
	HoldLive    = "live" // production has the commit
	HoldUnknown = "unknown"
)
