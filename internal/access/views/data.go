// Package views renders the Access page (/settings/access): one page of
// cards for everything that can get into the account. Every name, address
// and label on it comes from a request header or from the other machine, so
// all of it is printed through templ's escaping.
package views

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/a-h/templ"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	tokenviews "iamhero.dev/internal/apitoken/views"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// Pair kinds: which flow a typed code belongs to. They are also the
// `kind` field of the Approve/Deny buttons.
const (
	KindComputer = "computer"
	KindRunner   = "runner"
)

// MaxTokenRows is how many API tokens the card lists before it says "+N
// more": the full list, with create and revoke, is on the tokens page.
const MaxTokenRows = 8

// SessionRow is one signed-in browser; times are preformatted UTC.
type SessionRow struct {
	ID    string
	Label string
	IP    string
	// Method is how it signed in: google, magic, device, dev, ...
	Method string
	// Areas is the session's area limit; empty means all areas.
	Areas    []string
	Current  bool
	Created  string
	LastSeen string
	Expires  string
}

// PageData is what the Access page shows.
type PageData struct {
	Browsers []SessionRow
	// Limited is an area-limited sign-in: it sees its own browser only, and
	// the computer and token cards are not drawn (their pages answer 403).
	Limited bool
	// Computers are the tokens `iamhero login` handed out (Purpose computer).
	Computers []*tokenmodel.Token
	// Tokens are the other active tokens (made by hand, OAuth, runs).
	Tokens []*tokenmodel.Token
}

// Pair is a pairing waiting for the owner's answer: a computer or a runner.
type Pair struct {
	Kind    string
	Pairing *rmodel.Pairing
}

// CodeData is the "Approve a code" card and what a typed code found.
type CodeData struct {
	// Code is what was typed, kept in the field.
	Code  string
	Error string
	// Notice is the answer to an Approve or Deny, shown above the card.
	Notice string
	// Shown is the normalised code the cards below belong to; the page drops
	// them when the field stops holding that code (static/js/handlers.js).
	Shown string
	// Cards are the browser confirm cards (devicelogin) the code matched.
	Cards []templ.Component
	// Pairs are the computer and runner pairings the code matched.
	Pairs []Pair
	// Focus asks the browser to move focus after a swap: to the Approve
	// button when something matched, else to the code field. The first
	// paint of the page sets nothing, so a phone keyboard does not pop up.
	Focus bool
}

func itoa(n int) string { return strconv.Itoa(n) }

// lastUsed is the last-use time of a token, or "never".
func lastUsed(t *tokenmodel.Token) string {
	if t.LastUsedAt == nil {
		return "never"
	}
	return tokenviews.Age(*t.LastUsedAt)
}

// revokeConfirm is the confirm text of a browser's Revoke button.
func revokeConfirm(label string, current bool) string {
	if current {
		return "End this session? You will be signed out here."
	}
	return "Sign out " + label + "? It loses access on its next request."
}

// kindTitle is the heading of a pairing's confirm card.
func kindTitle(kind string) string {
	if kind == KindRunner {
		return "Pair this runner?"
	}
	return "Give this computer a token?"
}

// kindNote is the sentence under a pairing's confirm card.
func kindNote(kind string) string {
	if kind == KindRunner {
		return "Approve only if the machine shows the same code. A paired runner can take your tasks marked for an agent."
	}
	return "Approve only if the computer shows the same code. The token can read and change your tasks; you can revoke it below, in Computers."
}

// pairCode is the pairing's code as XXXX-XXXX.
func pairCode(p *rmodel.Pairing) string {
	if len(p.Code) != 8 {
		return p.Code
	}
	return p.Code[:4] + "-" + p.Code[4:]
}

// pairIP is the address the request came from, or "unknown" when the proxy
// chain did not pass one (an empty cell looks like a rendering bug).
func pairIP(p *rmodel.Pairing) string {
	if p.IP == "" {
		return "unknown"
	}
	return p.IP
}

// pairAge says how long ago the code was asked for, so a code that appeared
// a moment before the owner looked is told apart from an old one.
func pairAge(p *rmodel.Pairing) string {
	if p.CreatedAt.IsZero() {
		return "unknown"
	}
	d := utc.Now().Sub(p.CreatedAt)
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return itoa(int(d.Seconds())) + " s ago"
	}
	return itoa(int(d.Minutes())) + " min ago"
}

// decideVals is the hx-vals of an Approve/Deny button, built with
// json.Marshal so the code is never spliced into a string by hand.
func decideVals(kind, code string, approve bool) string {
	b, err := json.Marshal(map[string]string{"kind": kind, "code": code, "approve": strconv.FormatBool(approve)})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ageOf is how long ago a token was created.
func ageOf(t *tokenmodel.Token) string { return tokenviews.Age(t.CreatedAt) }

// firstTokens is the part of the list the card shows.
func firstTokens(rows []*tokenmodel.Token) []*tokenmodel.Token {
	if len(rows) > MaxTokenRows {
		return rows[:MaxTokenRows]
	}
	return rows
}
