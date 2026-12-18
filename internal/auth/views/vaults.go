package views

import "strings"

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
