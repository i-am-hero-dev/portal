package vault_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/errx"
)

func TestCheckLink_IncludesTheSource(t *testing.T) {
	task := &taskmodel.Task{TenantID: "alice", Source: &taskmodel.Source{URL: "vault:notes/m.md"}}
	assert.NoError(t, vault.CheckLink(task, "vault:notes/m.md", "alice"))
	assert.Equal(t, 404, errx.HTTPStatus(vault.CheckLink(task, "vault:notes/other.md", "alice")))
}

// vault_link (MCP) opens only links a person added; the source has no author
// and never counts.
func TestCheckHumanLink(t *testing.T) {
	task := &taskmodel.Task{
		TenantID: "alice", Source: &taskmodel.Source{URL: "vault:notes/m.md"},
		Links: []taskmodel.Link{{URL: "vault:notes/mine.md"}, {URL: "vault:notes/bot.md", ByAgent: true}},
	}
	assert.NoError(t, vault.CheckHumanLink(task, "vault:notes/mine.md", "alice"))
	for _, ref := range []string{"vault:notes/bot.md", "vault:notes/m.md", "vault:notes/none.md"} {
		assert.Equal(t, 404, errx.HTTPStatus(vault.CheckHumanLink(task, ref, "alice")), ref)
	}
}

// The same text names a different file for each member, so only the person who
// put the link on the task may open it: otherwise bob's agent could be led to
// read bob's own file through a link alice wrote.
func TestCheckLink_OnlyThePersonWhoAddedIt(t *testing.T) {
	task := &taskmodel.Task{
		TenantID: "team", Source: &taskmodel.Source{URL: "vault:notes/m.md", ByPerson: "alice"},
		Links: []taskmodel.Link{{URL: "vault:notes/a.md", ByPerson: "alice"}, {URL: "vault:notes/old.md"}},
	}
	assert.NoError(t, vault.CheckLink(task, "vault:notes/a.md", "alice"))
	assert.NoError(t, vault.CheckHumanLink(task, "vault:notes/a.md", "alice"))
	assert.NoError(t, vault.CheckLink(task, "vault:notes/m.md", "alice"))
	for _, ref := range []string{"vault:notes/a.md", "vault:notes/m.md"} {
		assert.Equal(t, 403, errx.HTTPStatus(vault.CheckLink(task, ref, "bob")), ref)
	}
	assert.Equal(t, 403, errx.HTTPStatus(vault.CheckHumanLink(task, "vault:notes/a.md", "bob")))
	assert.Equal(t, 403, errx.HTTPStatus(vault.CheckLink(task, "vault:notes/old.md", "alice")), "nobody is known to have added it")
	assert.Equal(t, 403, errx.HTTPStatus(vault.CheckLink(task, "vault:notes/a.md", "")), "no person, no file")
}
