package model

import "time"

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
// runner applies the same rules as `iamhero runner rm` (manual removal).
type RemoveRequest struct {
	Path    string `bson:"path"    json:"path"`
	Discard bool   `bson:"discard" json:"discard"`
}

// RemoveResult is what the runner did with a request.
type RemoveResult struct {
	Path    string    `bson:"path"    json:"path"`
	Removed bool      `bson:"removed" json:"removed"`
	Reason  string    `bson:"reason"  json:"reason"`
	At      time.Time `bson:"at"      json:"at"`
}
