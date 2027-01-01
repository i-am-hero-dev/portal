package layouts

import "strings"

// scopeChipText is the top-bar label of an area-limited sign-in:
// "WORK ONLY", or "WORK + HOME ONLY" for several areas.
func scopeChipText(areas []string) string {
	return strings.ToUpper(strings.Join(areas, " + ")) + " ONLY"
}
