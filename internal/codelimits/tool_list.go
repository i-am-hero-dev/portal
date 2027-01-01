package codelimits

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ListDiffers names what of the written tool list in the tree at top is not as want says,
// by the name of the file. An entry or a folder that is not there differs. An error means
// that the list could not be compared. Each open is confined: the checker vetted the
// entries before, and one may be swapped since.
func ListDiffers(top string, want map[string]string) ([]string, error) {
	dir := strings.TrimSuffix(toolList, "/")
	entries, err := ListConfined(top, dir)
	if err != nil && !gone(err) {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	var wrong []string
	for _, e := range entries {
		if _, ok := want[e.Name()]; !ok {
			wrong = append(wrong, e.Name()+" (no such tool)")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		raw, err := ReadConfined(top, toolList+name)
		if err != nil && !gone(err) {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		if err != nil || string(raw) != want[name] {
			wrong = append(wrong, name)
		}
	}
	return wrong, nil
}
