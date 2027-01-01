package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/apitoken/model"
)

func TestRights_ByScope(t *testing.T) {
	for role, want := range map[string][2]bool{ // works, reviews
		model.KeyProjectManager: {false, false}, model.KeyDispatcher: {false, false},
		model.KeyTechnicalLead: {false, true}, model.KeyExecutor: {true, false},
	} {
		got := (&model.Token{Role: role, Scopes: model.RoleScopes(role)}).Rights()
		assert.Equal(t, want, [2]bool{got.Works, got.Reviews}, role)
		assert.NotEmpty(t, got.Role, role)
	}
	old := (&model.Token{Scopes: []string{model.ScopeTasksWrite}}).Rights()
	assert.Equal(t, model.Rights{Works: true, Reviews: true}, old, "a key without a role keeps both")
}
