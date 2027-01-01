// Package webhook — page.go holds the settings page data.
package webhook

import (
	"github.com/a-h/templ"

	"iamhero.dev/internal/live"
	"iamhero.dev/internal/shared/views/components"
)

// PageData is rendered by Page/Panel.
type PageData struct {
	Subs   []*Subscription
	Hooks  []*InboundHook
	Events []string
	// BaseURL is the app origin, for showing inbound URLs.
	BaseURL string
	// NewSecret / NewHookURL are shown once after creation.
	// NewHookSecret is the inbound hook's signing secret.
	NewSecret, NewHookURL, NewHookSecret, NewSecretFor string
	Notice, Error                                      string
}

// webhookList makes a list follow its changes, with the count in the header
// (id "<name>-n"). The form below is outside.
func webhookList(name, heading string) templ.Attributes {
	a := components.LiveList(name+"-list", heading, "/settings/webhooks", live.ListWebhooks)
	a["hx-select-oob"] = "#" + name + "-n"
	return a
}
