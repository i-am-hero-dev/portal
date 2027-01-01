// Package views renders the "Push notifications" panel of the profile page.
package views

import (
	"crypto/sha256"
	"encoding/hex"
	"time"

	"iamhero.dev/internal/push/model"
	"iamhero.dev/pkg/useragent"
)

// PanelData feeds the panel.
type PanelData struct {
	// Enabled is false when the server has no VAPID keys: the panel then only says so.
	Enabled bool
	// PublicKey is the VAPID public key the browser subscribes with.
	PublicKey string
	Devices   []DeviceRow
	// LastTest is the line about the newest finished test, "" when none.
	LastTest   string
	LastFailed bool
	// PendingTest is the key of the test that still runs; the page waits for it.
	PendingTest string
}

// DeviceRow is one subscribed device.
type DeviceRow struct {
	ID    string
	Label string
	Added string
	// Hash is sha256(endpoint) in hex. The page script hashes this browser's
	// own endpoint and marks the row that matches as "this device"; the
	// endpoint itself (a capability URL) never reaches the HTML.
	Hash string
}

// Rows turns stored subscriptions into rows. The label comes from the
// fixed-word User-Agent parser, so a hostile header cannot put text on the page.
func Rows(subs []*model.Subscription) []DeviceRow {
	rows := make([]DeviceRow, 0, len(subs))
	for _, s := range subs {
		sum := sha256.Sum256([]byte(s.Endpoint))
		rows = append(rows, DeviceRow{
			ID: s.ID.Hex(), Label: useragent.Label(s.UserAgent),
			Added: s.CreatedAt.UTC().Format(time.DateOnly), Hash: hex.EncodeToString(sum[:]),
		})
	}
	return rows
}
