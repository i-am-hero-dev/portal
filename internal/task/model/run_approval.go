package model

import (
	"slices"
	"time"
)

// RunApproval is the owner's yes to a task's template (HERO-286): recorded
// when the owner starts a run of the task with a template: tag, copied to
// the next occurrence of a repeating task. A scheduled run starts on its
// own only while the template asks for no secret or host beyond what was
// approved; a new version that needs more waits for the owner again.
type RunApproval struct {
	// By is the person who said yes: only their machines run it. Empty on
	// approvals from before shared tenants, which are the tenant's person's.
	By       string    `bson:"by,omitempty"      json:"-"`
	Template string    `bson:"template"          json:"template"`
	Version  int       `bson:"version"           json:"version"`
	Secrets  []string  `bson:"secrets,omitempty" json:"secrets,omitempty"`
	Hosts    []string  `bson:"hosts,omitempty"   json:"hosts,omitempty"`
	At       time.Time `bson:"at"                json:"at"`
}

// Covers reports whether the approval is for template and already includes
// every secret and host it asks for now. Version and level are not
// compared on purpose: only the owner edits templates (owner tokens), so a
// new image or commands are the owner's own change; what needs a new yes
// is more access — a secret or a host — not more versions.
func (a *RunApproval) Covers(template string, secrets, hosts []string) bool {
	if a == nil || a.Template != template {
		return false
	}
	for _, s := range secrets {
		if !slices.Contains(a.Secrets, s) {
			return false
		}
	}
	for _, h := range hosts {
		if !slices.Contains(a.Hosts, h) {
			return false
		}
	}
	return true
}
