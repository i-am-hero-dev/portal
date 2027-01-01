package browserwalk

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWalk_AnotherAccountDoesNotCountForTheRole(t *testing.T) {
	w, _ := start(t, shop(t).URL, Role{"member", "/in?as=member"})
	steps := func() string {
		raw, err := os.ReadFile(filepath.Join(w.out, StepsFile))
		require.NoError(t, err)
		return string(raw)
	}
	w.ask(true, "member", "look")
	for _, as := range []string{"owner", ""} { // another account, and signed out
		assert.Contains(t, w.ask(true, "member", "send", "POST", "/in?as="+as), "does not count")
		assert.Contains(t, w.ask(true, "member", "open", "/home"), "does not count")
		assert.JSONEq(t, `{"member":1}`, steps())
	}
	w.ask(true, "member", "send", "POST", "/in?as=member")
	assert.Contains(t, w.ask(true, "member", "look"), "does not count", "the page is still the other one's")
	assert.NotContains(t, w.ask(true, "member", "open", "/home"), "does not count")
	assert.NotContains(t, w.ask(true, "member", "look"), "does not count")
	assert.JSONEq(t, `{"member":3}`, steps())
}

func TestWalk_ASignInThatSendsNowhereOpensTheStartPage(t *testing.T) {
	w, _ := start(t, shop(t).URL, Role{"quiet", "/in?as=quiet"})
	assert.Contains(t, w.ask(true, "quiet", "look"), "Hello quiet")
}
