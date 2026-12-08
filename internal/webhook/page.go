// Package webhook — page.go holds the settings page data.
package webhook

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
