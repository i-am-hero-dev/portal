// Package views provides templ-based HTML templates for auth pages.
package views

import "time"

// EnabledProviders indicates which auth providers are available for the login page.
type EnabledProviders struct {
	GitHub    bool
	Google    bool
	Apple     bool
	MagicLink bool
}

// HasAnyProvider returns true if at least one authentication method is enabled.
func (p EnabledProviders) HasAnyProvider() bool {
	return p.GitHub || p.Google || p.Apple || p.MagicLink
}

// HasAnyOAuth returns true if at least one OAuth provider is enabled.
func (p EnabledProviders) HasAnyOAuth() bool {
	return p.GitHub || p.Google || p.Apple
}

// ProfileData holds the data needed to render the user profile page.
type ProfileData struct {
	Email              string
	DisplayName        string
	AvatarURL          string
	Bio                string
	EmailNotifications bool
	DigestFrequency    string
	Providers          []ProviderInfo
	// Theme is the saved UI theme (system, light, dark); "" = system.
	Theme string
	// Vaults are the user's files-proxy machines (Vaults panel).
	Vaults VaultsData
	// Saved shows the "saved" line after a successful update.
	Saved bool
}

// ProviderInfo describes an auth provider and whether the user has linked it.
type ProviderInfo struct {
	Name   string
	Linked bool
}

// withSaved marks the data for the "saved" line after an update.
func withSaved(d *ProfileData) ProfileData {
	out := *d
	out.Saved = true
	return out
}

// VaultRow is one vault in the Profile "Vaults" panel
// (HERO-117): the vault it serves and whether it checked in recently.
type VaultRow struct {
	Name   string
	State  string // online, offline, never, disabled
	Host   string // public host of the proxy, "" before the first heartbeat
	Detail string // "9 files · 0.1.0+3a9c0f1 · seen 15:03 UTC", preformatted
	// Outdated: the machine runs an older files-proxy release than this hub.
	Outdated bool
	// OfflineIn: how long until an online vault counts as offline.
	OfflineIn time.Duration
}

// VaultsData feeds the Vaults panel. Code is a fresh enroll code (shown
// once, after add or "Code"), CodeFor the vault it is for.
type VaultsData struct {
	Rows    []VaultRow
	Name    string // the name typed in, kept in the field after an error
	Code    string
	CodeFor string
	HubURL  string
	Error   string
}

// MagicLinkConfirmData is what the sign-in confirm page needs: the one-time
// token from the link and the nonce that ties the POST to this browser.
type MagicLinkConfirmData struct {
	Token string
	Nonce string
}
