package views

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// taskWith is a task of alice's personal tenant with these links and source.
func taskWith(t *testing.T, links []model.Link, src *model.Source) *model.Task {
	t.Helper()
	id, err := bson.ObjectIDFromHex("6b080f2d710000000000e197")
	require.NoError(t, err)
	return &model.Task{ID: id, TenantID: "alice", Links: links, Source: src}
}

// A file in another member's vault is shown on a shared task but has no link,
// no player and no Confirm button for anybody else.
func TestOthersVault_IsShownButDoesNotOpen(t *testing.T) {
	tk := taskWith(t, []model.Link{{URL: "vault:notes/a.md", ByAgent: true, ByPerson: "alice"}},
		&model.Source{Title: "sync", URL: "vault:notes/rec.m4a", Offset: 75, ByPerson: "alice"})
	tk.TenantID = "team"

	for _, out := range []string{renderLinkPanel(t, tk, "bob"), renderSource(t, SourcePanel(NewSourceData(tk, "bob")))} {
		assert.Contains(t, out, "another member's vault")
		assert.NotContains(t, out, "/vault/open")
		assert.NotContains(t, out, "/confirm")
		assert.NotContains(t, out, "<audio")
	}
	assert.Contains(t, renderLinkPanel(t, tk, "alice"), "/confirm")
	assert.Contains(t, renderLinkPanel(t, tk, "alice"), "/vault/open")
	assert.Contains(t, renderSource(t, SourcePanel(NewSourceData(tk, "alice"))), "<audio")
}

// Removing or clearing what only its person can add back says so.
func TestOthersVault_RemovalSaysItCannotComeBack(t *testing.T) {
	assert.Contains(t, linkDeleteConfirm(LinkItem{OthersVault: true}), "cannot add it back")
	assert.Equal(t, "Remove this link?", linkDeleteConfirm(LinkItem{}))
	assert.Contains(t, sourceClearConfirm(SourceData{OthersVault: true}), "cannot add it back")
	assert.Equal(t, "Clear the source of this task?", sourceClearConfirm(SourceData{}))
}
