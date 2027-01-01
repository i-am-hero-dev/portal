package model

import (
	"slices"
	"strings"
	"time"
)

// Folder states a runner reports for its run folders (HERO-178).
const (
	FolderLive   = "live"
	FolderDirty  = "dirty"
	FolderMerged = "merged"
	FolderIdle   = "idle"
)

// FolderStatus is one run folder as the runner sees it (from runs.json and
// git). Runner-supplied text: shown only through templ.
type FolderStatus struct {
	Path    string `bson:"path"    json:"path"`
	TaskKey string `bson:"taskKey" json:"taskKey"`
	Repo    string `bson:"repo"    json:"repo"`
	State   string `bson:"state"   json:"state"`
	// Sweep is why the last daily sweep kept it (HERO-168), "" before one.
	Sweep string `bson:"sweep,omitempty" json:"sweep,omitempty"`
}

// RemoveRequest is the owner asking a runner to remove one folder; the
// runner applies the same rules as `iamhero rm` (manual removal).
type RemoveRequest struct {
	Path    string `bson:"path"    json:"path"`
	Discard bool   `bson:"discard" json:"discard"`
}

// RemoveAsk is a removal that waits for the runner's answer.
type RemoveAsk struct {
	Path string    `bson:"path"`
	At   time.Time `bson:"at"`
	// Last is the time (the runner's clock) of the result for this path that was
	// known when the owner asked: any other one is the answer.
	Last time.Time `bson:"last,omitempty"`
}

// Answered says whether the runner's report settles the request: the folder is
// gone, or there is a newer result for it.
func (a *RemoveAsk) Answered(st *Status) bool {
	if res := st.LastRemoval(a.Path); res != nil && !res.At.Truncate(time.Millisecond).Equal(a.Last.Truncate(time.Millisecond)) {
		return true
	}
	return !slices.ContainsFunc(st.Folders, func(f FolderStatus) bool { return f.Path == a.Path })
}

// LastRemoval is the newest removal result for path, nil when none.
func (s *Status) LastRemoval(path string) *RemoveResult {
	for i := len(s.Removals) - 1; i >= 0; i-- {
		if s.Removals[i].Path == path {
			return &s.Removals[i]
		}
	}
	return nil
}

// DefaultChange is what a runner did with the owner's "make this login the
// default" request: applied, or refused with the reason. The runner reports it
// in its hello until the hub has it; the hub keeps the last one on the runner
// so the page can show it (At is set by the hub).
type DefaultChange struct {
	Profile string    `bson:"profile"          json:"profile"`
	Applied bool      `bson:"applied"          json:"applied"`
	Reason  string    `bson:"reason,omitempty" json:"reason,omitempty"`
	At      time.Time `bson:"at,omitempty"     json:"-"`
}

// Clean clips the machine-written reason to one short line.
func (d *DefaultChange) Clean() {
	d.Reason = strings.Join(strings.Fields(d.Reason), " ")
	if r := []rune(d.Reason); len(r) > 300 {
		d.Reason = string(r[:300])
	}
}

// RemoveResult is what the runner did with a request.
type RemoveResult struct {
	Path    string    `bson:"path"    json:"path"`
	Removed bool      `bson:"removed" json:"removed"`
	Reason  string    `bson:"reason"  json:"reason"`
	At      time.Time `bson:"at"      json:"at"`
}
