// Package views renders the connect page (/settings/hook-login, reached from Access), where the owner approves the
// code `iamhero login` printed.
package views

import (
	"encoding/json"
	"fmt"
	"time"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// PageData is the data of the approval page.
type PageData struct {
	// Pending is a pairing the owner opened by code, to approve or deny.
	Pending *model.Pairing
	// PendingCode is that code as XXXX-XXXX.
	PendingCode string
	// Code is what the owner typed, kept in the field after an error.
	Code   string
	Error  string
	Notice string
}

// decideVals is the hx-vals of an approve/deny button, built with
// json.Marshal so the code is never spliced into a string by hand.
func decideVals(code string, approve bool) string {
	b, err := json.Marshal(map[string]string{"code": code, "approve": fmt.Sprint(approve)})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// pendingIP is the address the request came from, or "unknown" when the
// proxy chain did not pass one (an empty cell looks like a rendering bug).
func pendingIP(p *model.Pairing) string {
	if p.IP == "" {
		return "unknown"
	}
	return p.IP
}

// pendingAge says how long ago the code was asked for, so a code that
// appeared a moment before the owner looked is told apart from an old one.
func pendingAge(p *model.Pairing) string {
	if p.CreatedAt.IsZero() {
		return "unknown"
	}
	d := utc.Now().Sub(p.CreatedAt)
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%d s ago", int(d.Seconds()))
	}
	return fmt.Sprintf("%d min ago", int(d.Minutes()))
}
