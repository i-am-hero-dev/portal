package model

import "time"

// Takedown scopes of the Pages panel.
const (
	TakedownPage    = "page"
	TakedownAccount = "account"
)

// Takedown is one switch-off shown in the admin Pages panel: a page by its
// slug, or an account by its id (and e-mail when it could be found).
type Takedown struct {
	Scope string
	// Value is the slug (page) or the tenant id (account), what Enable needs.
	Value string
	// Label is what the owner reads: the page title, or the account e-mail.
	Label  string
	Reason string
	At     time.Time
}
