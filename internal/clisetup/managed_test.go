package clisetup

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeAllowlist(t *testing.T) {
	out, changed, err := MergeAllowlist(nil)
	require.NoError(t, err)
	assert.True(t, changed)
	var doc struct {
		ChannelsEnabled bool    `json:"channelsEnabled"`
		Allowed         []entry `json:"allowedChannelPlugins"`
	}
	require.NoError(t, json.Unmarshal(out, &doc))
	assert.True(t, doc.ChannelsEnabled)
	assert.Contains(t, doc.Allowed, entry{"iamhero", "iamhero"})
	assert.Contains(t, doc.Allowed, entry{"claude-plugins-official", "telegram"}, "a new list keeps the official channels")

	_, changed, err = MergeAllowlist(out)
	require.NoError(t, err)
	assert.False(t, changed, "second run changes nothing")

	// An existing admin list is extended, not replaced, and other keys stay.
	existing := []byte(`{"model":"x","channelsEnabled":true,"allowedChannelPlugins":[{"marketplace":"acme","plugin":"alerts"}]}`)
	out, changed, err = MergeAllowlist(existing)
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, string(out), `"model": "x"`)
	require.NoError(t, json.Unmarshal(out, &doc))
	assert.Equal(t, []entry{{"acme", "alerts"}, {"iamhero", "iamhero"}}, doc.Allowed)

	_, _, err = MergeAllowlist([]byte(`[1]`))
	assert.Error(t, err)
}

func TestAllowed(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/m.json"
	ok, err := Allowed(p)
	require.NoError(t, err)
	assert.False(t, ok, "no file")
	require.NoError(t, os.WriteFile(p, []byte(`{"channelsEnabled":true,"allowedChannelPlugins":[{"marketplace":"iamhero-local","plugin":"iamhero-channel"}]}`), 0o600))
	ok, err = Allowed(p)
	require.NoError(t, err)
	assert.False(t, ok, "an old local entry is not the plugin")
	changed, err := WriteAllowlist(p)
	require.NoError(t, err)
	assert.True(t, changed)
	ok, err = Allowed(p)
	require.NoError(t, err)
	assert.True(t, ok)
}
