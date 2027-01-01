package entitlements

import "testing"

// HERO-265 review: every spelling the router accepts lands on the same surface.
func TestNormPath_RouterSpellingsLandOnOneSurface(t *testing.T) {
	for raw, want := range map[string]surface{
		"/API/v1/tasks": surfaceAPI, "//api/v1/tasks": surfaceAPI, "/Api/./v1": surfaceAPI,
		"/MCP": surfaceMCP, "/mcp/": surfaceMCP, "/today": surfaceWeb,
	} {
		if got := surfaceOf(normPath(raw)); got != want {
			t.Errorf("%s: got %v, want %v", raw, got, want)
		}
	}
	if !exempt(normPath("/Hooks/in/ihk_x")) {
		t.Error("a hook in any case is exempt from the per-user limit, as before")
	}
}
