package layouts

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A keyless link in the views list keeps the hotkey column, so its label
// lines up with the numbered ones.
func TestNavLink_KeySlotKeepsLabelsAligned(t *testing.T) {
	var b strings.Builder
	require.NoError(t, navLink(NavLink{Href: "/all?questions=open", Label: "questions", KeySlot: true}).Render(context.Background(), &b))
	require.Contains(t, b.String(), `<span class="t-k" aria-hidden="true"></span>`)
	b.Reset()
	require.NoError(t, navLink(NavLink{Href: "/settings", Label: "settings"}).Render(context.Background(), &b))
	require.NotContains(t, b.String(), "t-k", "lists without hotkeys stay as they were")
}
