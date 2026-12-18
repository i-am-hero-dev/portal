package model

import "time"

// Triage is the suggestion for processing an inbox item (HERO-315): which
// project, title, tags and type the task would get, and whether it repeats
// an open task. The waiter's inbox triage writes it; the inbox page fills
// the process form from it and MCP list_inbox returns it. It only suggests:
// nothing is filed until the owner (or an agent) processes the item.
//
// Every field was checked against the tenant's data when stored: a project
// or duplicate that does not exist is left empty, never guessed.
type Triage struct {
	ProjectKey  string   `bson:"projectKey,omitempty"  json:"project_key,omitempty"`
	Title       string   `bson:"title,omitempty"       json:"title,omitempty"`
	Tags        []string `bson:"tags,omitempty"        json:"tags,omitempty"`
	Type        string   `bson:"type,omitempty"        json:"type,omitempty"`
	Someday     bool     `bson:"someday,omitempty"     json:"someday,omitempty"`
	DuplicateOf string   `bson:"duplicateOf,omitempty" json:"duplicate_of,omitempty"`
	Reason      string   `bson:"reason,omitempty"      json:"reason,omitempty"`
	// Error is set when no suggestion could be made (model down, bad
	// answer); the item is tried again after a while and the page shows
	// nothing.
	Error string    `bson:"error,omitempty" json:"-"`
	At    time.Time `bson:"at"              json:"at"`
}

// Useful reports whether the triage has anything to show.
func (t *Triage) Useful() bool {
	return t != nil && t.Error == "" && (t.ProjectKey != "" || t.Title != "" || t.DuplicateOf != "")
}
