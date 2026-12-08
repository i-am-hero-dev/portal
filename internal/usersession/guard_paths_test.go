package usersession

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestBlockedForScoped_RouterEquivalentPaths: Fiber routes case-insensitively
// and ignores a trailing slash, so every spelling it would serve as a blocked
// page must be blocked too (HERO-251).
func TestBlockedForScoped_RouterEquivalentPaths(t *testing.T) {
	for _, base := range scopedBlocked {
		upper := strings.ToUpper(base)
		mixed := base[:2] + strings.ToUpper(base[2:3]) + base[3:]
		variants := []string{
			base, base + "/", upper, upper + "/", mixed, mixed + "/",
			base + "/sub", upper + "/Sub/", "/" + base, base + "//", strings.Replace(base, "/", "//", 1),
			"/x/.." + base, strings.Replace(base, "/s", "/%73", 1), strings.ReplaceAll(base, "/", "/./"),
		}
		for _, v := range variants {
			assert.Truef(t, blockedForScoped(v), "%q must be blocked", v)
		}
	}
	for _, ok := range []string{"/", "/all", "/settings", "/settings/", "/Settings/Profile", "/tasks/abc", "/logout"} {
		assert.Falsef(t, blockedForScoped(ok), "%q stays open", ok)
	}
}
