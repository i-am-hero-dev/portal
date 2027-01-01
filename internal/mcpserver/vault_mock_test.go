package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const vaultRef = "vault:Notes/brief.md"

// vaultTools wires the vaults and the link editor; WORK-1 is of the tenant u1.
func (r *rig) vaultTools() (*mcpmocks.Vaults, *taskmocks.LinkEditor) {
	vaults, editor := mcpmocks.NewVaults(r.t), taskmocks.NewLinkEditor(r.t)
	r.cfg.LinkEditor, r.work.TenantID = editor, "u1"
	return vaults, editor
}

func withVaultMock(v *mcpmocks.Vaults) func(*mcpserver.Server) {
	return func(s *mcpserver.Server) { s.WithVaults(v) }
}

func openVaultRef(ref string) map[string]any {
	return map[string]any{"task_key": "WORK-1", "ref": ref}
}

// A vault file opens only through a link a person put on the task; a token
// limited to areas writes no vault link and manages no vault.
func TestVaultLink_FullAccessOnly(t *testing.T) {
	r := newRig(t)
	vaults, editor := r.vaultTools()
	other := map[string]any{"task_key": "WORK-1", "url": "vault:Notes/other.md"}
	editor.EXPECT().AddLink(mock.Anything, r.work.ID.Hex(), taskmodel.Link{URL: "https://example.com/x"}).Return(r.work, nil).Once()
	r.serve(withVaultMock(vaults))

	assert.Contains(t, r.refused("vault_link", openVaultRef(vaultRef)), "press Confirm", "not a link of the task")
	r.work.Links = []taskmodel.Link{{URL: vaultRef, ByAgent: true}}
	assert.Contains(t, r.refused("vault_link", openVaultRef(vaultRef)), "press Confirm", "a link an agent added never opens")
	assert.Contains(t, r.refused("vault_link", openVaultRef("vault:Notes/../.env")), "press Confirm")

	r.work.Links = []taskmodel.Link{{URL: vaultRef}}
	vaults.EXPECT().Mint(mock.Anything, vaultRef, "WORK-1", agentToken).Return(&vault.Link{URL: "https://files.test/f/abc", ExpiresAt: utc.Now()}, nil).Once()
	assert.Contains(t, r.must("vault_link", openVaultRef(vaultRef)), `"url":"https://files.test/f/abc"`)

	r.as = limitedToWork
	vaults.EXPECT().Mint(mock.Anything, vaultRef, "WORK-1", agentToken).Return(nil, errx.Forbidden("vault files are not available to a token limited to areas")).Once()
	got := r.refused("vault_link", openVaultRef(vaultRef))
	assert.Contains(t, got, "limited to areas")
	assert.NotContains(t, got, "/f/")
	assert.Contains(t, r.refused("add_link", other), "limited to areas")
	r.must("add_link", map[string]any{"task_key": "WORK-1", "url": "https://example.com/x"})
	for tool, args := range map[string]map[string]any{"vault_list": {}, "vault_create": {"name": "x"}} {
		assert.Contains(t, r.refused(tool, args), "not limited to areas", tool)
	}
}

// A vault: link with an unknown or wrongly spelled vault is refused when it is
// written, as a link or as the source, with the names that can be used.
func TestVaultRefs_CheckedOnWrite(t *testing.T) {
	r := newRig(t)
	vaults, editor := r.vaultTools()
	vaults.EXPECT().List(mock.Anything).Return([]*vault.Vault{{Name: "Notes"}}, nil)
	editor.EXPECT().AddLink(mock.Anything, r.work.ID.Hex(), taskmodel.Link{URL: vaultRef}).Return(r.work, nil).Once()
	r.serve(withVaultMock(vaults))

	got := r.refused("add_link", map[string]any{"task_key": "WORK-1", "url": "vault:notes/brief.md"})
	assert.Contains(t, got, `no vault "notes"`)
	assert.Contains(t, got, "your vaults: Notes")
	r.refused("update_task", map[string]any{"task_key": "WORK-1", "links": []map[string]any{{"url": "vault:nope/a.md"}}})
	r.refused("update_task", map[string]any{"task_key": "WORK-1", "source": map[string]any{"kind": "meeting", "url": "vault:nope/m.md"}})
	r.must("add_link", map[string]any{"task_key": "WORK-1", "url": vaultRef})
}

// In a shared tenant another member's vault link neither opens nor becomes the
// source, though their list of links can be sent back as it is.
func TestVaultLink_AnotherMembersVault(t *testing.T) {
	r := newRig(t)
	vaults, _ := r.vaultTools()
	r.work.Links = []taskmodel.Link{{URL: vaultRef}, {URL: "vault:Notes/agent.md", ByAgent: true}}
	r.caller = actor.Actor{ID: "bob", Type: actor.TypeUser}
	r.as = func(ctx context.Context) context.Context { return actor.WithPerson(ctx, "bob") }
	vaults.EXPECT().List(mock.MatchedBy(func(ctx context.Context) bool { return actor.FromContext(ctx, "").ID == "bob" })).Return([]*vault.Vault{{Name: "Drafts"}}, nil)
	r.updates(r.work, func(in *task.UpdateInput) bool { return in.Links != nil && len(*in.Links) == 3 }, nil)
	r.serve(withVaultMock(vaults))
	update := func(field string, v any) map[string]any { return map[string]any{"task_key": "WORK-1", field: v} }

	assert.Contains(t, r.must("vault_list", map[string]any{}), `"name":"Drafts"`)
	r.must("update_task", update("links", []map[string]any{{"url": vaultRef}, {"url": "vault:Notes/agent.md"}, {"url": "https://example.com/x"}}))
	assert.Contains(t, r.refused("update_task", update("links", []map[string]any{{"url": "vault:Notes/new.md"}})), "no vault", "a new link needs a vault of one's own")
	r.refused("update_task", update("source", map[string]any{"url": vaultRef}))
	assert.Contains(t, r.refused("vault_link", openVaultRef(vaultRef)), "another member's vault")
}
