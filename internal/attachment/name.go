package attachment

import (
	"path/filepath"
	"strings"

	"iamhero.dev/pkg/utc"
)

// cleanName keeps a short, safe file name for display and download.
func cleanName(name, ext string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == '"' || r == 0x7f {
			return -1 // drop control characters and quotes
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 80 {
		// Keep the extension: it decides the type.
		end := []rune(filepath.Ext(name))
		if len(end) > 10 {
			end = nil
		}
		name = string(r[:80-len(end)]) + string(end)
	}
	if name == "" || name == "image.png" || name == "blob" {
		name = "screenshot-" + utc.Now().Format("2006-01-02-150405") + ext
	}
	return name
}
