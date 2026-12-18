// Package views renders Settings → Runners.
package views

import (
	"encoding/json"
	"fmt"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// PageData is the data of the runners page.
type PageData struct {
	// Runners are the paired (not revoked) ones; Revoked is filled only when
	// ShowRevoked (?revoked=1); RevokedCount always (HERO-245).
	Runners      []*model.Runner
	Revoked      []*model.Runner
	RevokedCount int
	ShowRevoked  bool
	// Now is the clock used for "online" and "last seen".
	Now time.Time
	// Pending is a pairing the owner opened by code, to approve or deny.
	Pending *model.Pairing
	// PendingCode is that code as XXXX-XXXX.
	PendingCode string
	// Code is what the owner typed, kept in the field after an error.
	Code   string
	Error  string
	Notice string
	// RowNote is a refusal shown inside one runner's row (RowNoteRunner is
	// its id), next to the button that was pressed, not at the page top.
	RowNote, RowNoteRunner string
	// Endpoints are the projects' model endpoints (HERO-158); ProjectKeys
	// fill the form's project choice.
	Endpoints []*model.Endpoint
	// Defaults are the projects' run defaults (HERO-196); DefaultsErr the
	// reason the last save was refused.
	Defaults    []*model.RunDefault
	DefaultsErr string
	// DefaultsProject keeps the form's project after a save or an error.
	DefaultsProject string
	ProjectKeys     []string
	// ProjectRepos are each project's repos (owner/name) by project key: the
	// default repo choice of the defaults form (HERO-183).
	ProjectRepos map[string][]string
	EndpointErr  string
	// EndpointProject / EndpointBase keep what was typed after an error
	// (the key is a secret and is never sent back).
	EndpointProject string
	EndpointBase    string
	// LimitWarnings is the weekly-limit warning text of a profile, by
	// WarningKey(runner id, profile name); a profile without one is absent.
	LimitWarnings map[string]string
}

// lastSeen is "never", "12s ago", "5m ago" or a date.
func lastSeen(r *model.Runner, now time.Time) string {
	if r.LastSeenAt == nil {
		return "never"
	}
	d := now.Sub(*r.LastSeenAt)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	}
	return r.LastSeenAt.UTC().Format("2006-01-02 15:04")
}

// checkChip is the colour class of a doctor line.
func checkChip(level string) string {
	switch level {
	case model.CheckOK:
		return "t-c-teal"
	case model.CheckWarn:
		return "t-s-amber"
	}
	return "t-s-red"
}

// limits spells the runner's limits.
func limits(st *model.Status) string {
	return fmt.Sprintf("max %d runs · keeps %d GB free · %.0f GB free now", st.MaxRuns, st.MinFreeGB, st.FreeGB)
}

// decideVals is the hx-vals JSON of the approve/deny buttons (built with
// json.Marshal: no data inside hand-written attribute strings).
func decideVals(code string, approve bool) string {
	b, err := json.Marshal(map[string]string{"code": code, "approve": fmt.Sprint(approve)})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// pendingIP is the address the pairing request came from, or "unknown" when
// the proxy chain did not pass one (an empty cell looks like a rendering bug).
func pendingIP(p *model.Pairing) string {
	if p.IP == "" {
		return "unknown"
	}
	return p.IP
}

// pendingAge says how long ago the pairing was asked for, so a code that
// appeared a moment before the owner looked is told apart from an old one.
func pendingAge(p *model.Pairing) string {
	if p.CreatedAt.IsZero() {
		return "unknown"
	}
	d := utc.Now().Sub(p.CreatedAt)
	switch {
	case d < 0 || d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%d s ago", int(d.Seconds()))
	}
	return fmt.Sprintf("%d min ago", int(d.Minutes()))
}
