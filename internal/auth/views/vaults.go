package views

import (
	"strings"
	"time"

	"github.com/a-h/templ"

	"iamhero.dev/internal/live"
	"iamhero.dev/internal/shared/views/components"
)

// vaultChip colours the state chip: green online, red offline, grey otherwise.
func vaultChip(state string) string {
	switch state {
	case "online":
		return "t-chip t-s-green"
	case "offline":
		return "t-chip t-s-red"
	default:
		return "t-chip t-c-gray"
	}
}

// vaultStateLabel is the chip text ("never" reads "NOT ENROLLED").
func vaultStateLabel(state string) string {
	if state == "never" {
		return "NOT ENROLLED"
	}
	return strings.ToUpper(state)
}

// vaultList makes the rows follow their changes, with the count in the header.
// The enroll code, shown once, and the add form are outside.
func vaultList() templ.Attributes {
	a := components.LiveList("vaults-list", "vaults-h", "/profile/vaults", live.ListVaults)
	a["hx-select-oob"] = "#vaults-n"
	return a
}

// offlineIn is how long until the first online vault counts as offline, 0 when
// none is online: its machine sends nothing then, so the list looks again.
func offlineIn(rows []VaultRow) time.Duration {
	var first time.Duration
	for _, r := range rows {
		if d := r.OfflineIn; d > 0 && (first == 0 || d < first) {
			first = d
		}
	}
	return first
}
