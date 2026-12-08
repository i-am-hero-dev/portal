//go:build integration

package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/mg"
)

// newTestVaults builds the vault service with a test key and one online
// vault "Notes" owned by the fixture's tenant.
func newTestVaults(owner context.Context, t *testing.T, ses *mg.Session) *vault.Service {
	t.Helper()
	st := vault.NewStore(ses.Collection("vaults"))
	require.NoError(t, st.EnsureIndexes(context.Background()))
	keys, err := vault.ParseKeyring("k1:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=")
	require.NoError(t, err)
	svc := vault.New(st, keys, audit.NewNoOpService())
	_, code, err := svc.Create(owner, "Notes")
	require.NoError(t, err)
	en, err := svc.Enroll(context.Background(), code)
	require.NoError(t, err)
	_, err = svc.Heartbeat(context.Background(), en.Token, vault.BeatIn{BaseURL: "https://files.test", Healthy: true})
	require.NoError(t, err)
	return svc
}

// HERO-119/127: a full-access agent links and opens a vault file on a task;
// an area-limited agent gets no vault access at all (owner decision): area
// limits cover tasks, not vault files.
func TestVaultLink_FullAccessOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	*f.unlimited = true
	text, isErr := f.call(t, "vault_link", map[string]any{"task_key": f.workKey, "ref": "vault:Notes/brief.md"})
	assert.True(t, isErr, "not a link of the task yet: %s", text)
	_, isErr = f.call(t, "add_link", map[string]any{"task_key": f.workKey, "url": "vault:Notes/brief.md"})
	require.False(t, isErr)
	text, isErr = f.call(t, "vault_link", map[string]any{"task_key": f.workKey, "ref": "vault:Notes/brief.md"})
	assert.True(t, isErr, "a link an agent added never opens (HERO-264): %s", text)
	// The owner (a person) adds the same link: now it opens.
	_, err := f.tasks.(task.LinkEditor).AddLink(f.owner, f.workID, taskmodel.Link{URL: "vault:Notes/brief.md"})
	require.NoError(t, err)
	text, isErr = f.call(t, "vault_link", map[string]any{"task_key": f.workKey, "ref": "vault:Notes/brief.md"})
	require.False(t, isErr, text)
	assert.Contains(t, text, `"url":"https://files.test/f/`)
	text, isErr = f.call(t, "vault_link", map[string]any{"task_key": f.workKey, "ref": "vault:Notes/../.env"})
	assert.True(t, isErr, text)

	*f.unlimited = false
	text, isErr = f.call(t, "vault_link", map[string]any{"task_key": f.workKey, "ref": "vault:Notes/brief.md"})
	assert.True(t, isErr, "limited agent cannot open even a link that is on its task: %s", text)
	assert.Contains(t, text, "limited to areas")
	assert.NotContains(t, text, "/f/")
	text, isErr = f.call(t, "add_link", map[string]any{"task_key": f.workKey, "url": "vault:Notes/other.md"})
	assert.True(t, isErr, "limited agent cannot write vault: links: %s", text)
	_, isErr = f.call(t, "add_link", map[string]any{"task_key": f.workKey, "url": "https://example.com/x"})
	assert.False(t, isErr, "other links still work")
	for _, tool := range []string{"vault_list", "vault_create"} {
		text, isErr = f.call(t, tool, map[string]any{"name": "x"})
		assert.True(t, isErr, "%s needs an unlimited token: %s", tool, text)
	}
}

// A vault: link with an unknown or wrongly spelled vault is refused when it
// is written, with the names the agent can use.
func TestVaultRefs_CheckedOnWrite(t *testing.T) {
	if testing.Short() {
		t.Skip("needs docker")
	}
	f := setup(t)
	*f.unlimited = true
	text, isErr := f.call(t, "add_link", map[string]any{"task_key": f.workKey, "url": "vault:notes/brief.md"})
	assert.True(t, isErr, text)
	assert.Contains(t, text, `no vault "notes"`)
	assert.Contains(t, text, "your vaults: Notes")

	text, isErr = f.call(t, "update_task", map[string]any{"task_key": f.workKey, "links": []map[string]any{{"url": "vault:nope/a.md"}}})
	assert.True(t, isErr, text)

	text, isErr = f.call(t, "update_task", map[string]any{"task_key": f.workKey, "source": map[string]any{"kind": "meeting", "url": "vault:nope/m.md"}})
	assert.True(t, isErr, "source is checked too: %s", text)

	text, isErr = f.call(t, "add_link", map[string]any{"task_key": f.workKey, "url": "vault:Notes/brief.md"})
	assert.False(t, isErr, text)
}
