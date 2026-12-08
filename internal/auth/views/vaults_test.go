package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func render(t *testing.T, d VaultsData) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, VaultsPanel(d).Render(context.Background(), &buf))
	return buf.String()
}

func TestVaultsPanel(t *testing.T) {
	out := render(t, VaultsData{})
	assert.Contains(t, out, `class="t-empty"`, "empty = one line")
	assert.Contains(t, out, `hx-post="/profile/vaults"`, "the add field is in the header")

	out = render(t, VaultsData{HubURL: "https://iamhero.dev", Rows: []VaultRow{
		{Name: "notes", State: "online", Host: "files.iamhero.dev", Detail: "9 files", Outdated: true},
		{Name: "studio", State: "disabled", Host: `<img src=x onerror=alert(1)>`},
	}})
	assert.Contains(t, out, "t-s-green\">ONLINE<")
	assert.Contains(t, out, ">UPDATE<", "an old release is flagged")
	assert.Contains(t, out, `hx-post="/profile/vaults/studio/enable"`)
	assert.Contains(t, out, `hx-post="/profile/vaults/notes/disable"`)
	assert.NotContains(t, out, "<img")

	out = render(t, VaultsData{HubURL: "https://iamhero.dev", Code: "ABC", CodeFor: "studio", Error: ""})
	assert.Contains(t, out, "files-proxy enroll ABC --hub https://iamhero.dev")
	out = render(t, VaultsData{Error: `vault "x" already exists`})
	assert.Contains(t, out, `class="t-form-error"`)
}
