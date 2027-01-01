package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/apitoken/model"
)

var allScopes = []string{
	model.ScopeTasksRead, model.ScopeTasksWrite, model.ScopeTasksWork, model.ScopeTasksDispatch,
	model.ScopeReviewsWrite, model.ScopeReleasesWrite, model.ScopeOrchestratorManage,
}

func held(t *model.Token) []string {
	var out []string
	for _, s := range allScopes {
		if t.HasScope(s) {
			out = append(out, s)
		}
	}
	return out
}

func TestKeyRole_WhatEachMay(t *testing.T) {
	for role, want := range map[string][]string{
		model.KeyProjectManager: {model.ScopeTasksRead, model.ScopeTasksWrite, model.ScopeReleasesWrite, model.ScopeOrchestratorManage},
		model.KeyDispatcher:     {model.ScopeTasksRead, model.ScopeTasksWrite, model.ScopeTasksDispatch},
		model.KeyTechnicalLead:  {model.ScopeTasksRead, model.ScopeReviewsWrite},
		model.KeyExecutor:       {model.ScopeTasksRead, model.ScopeTasksWrite, model.ScopeTasksWork},
		model.KeyProductOwner:   nil,
		model.KeyFinance:        nil,
	} {
		assert.Equal(t, want, held(&model.Token{Role: role, Scopes: model.RoleScopes(role)}), role)
	}
}

// Who does the work does not judge it, and who manages the process does no work.
func TestKeyRole_PairsThatNeverMeet(t *testing.T) {
	for _, r := range model.KeyRoles {
		k := &model.Token{Role: r.ID, Scopes: r.Scopes}
		assert.False(t, k.HasScope(model.ScopeTasksWork) && k.HasScope(model.ScopeReviewsWrite), "%s is author and reviewer", r.ID)
		assert.False(t, k.HasScope(model.ScopeTasksWork) && k.HasScope(model.ScopeOrchestratorManage), "%s manages and does tasks", r.ID)
		assert.False(t, k.HasScope(model.ScopeTasksDispatch) && k.HasScope(model.ScopeOrchestratorManage), "%s sets its own limits", r.ID)
	}
}

// A key from before roles does what it did, and no key gets the orchestrator
// but the project manager's: not by its stored scopes, and no run.
func TestHasScope_OldKeysAndTheOrchestrator(t *testing.T) {
	old := &model.Token{Scopes: []string{model.ScopeTasksRead, model.ScopeTasksWrite}}
	assert.Equal(t, []string{model.ScopeTasksRead, model.ScopeTasksWrite, model.ScopeTasksWork, model.ScopeTasksDispatch, model.ScopeReviewsWrite}, held(old))
	assert.Equal(t, []string{model.ScopeTasksRead}, held(&model.Token{Scopes: []string{model.ScopeTasksRead}}))
	assert.False(t, (&model.Token{Scopes: allScopes}).HasScope(model.ScopeOrchestratorManage))
	assert.False(t, (&model.Token{Role: model.KeyDispatcher, Scopes: allScopes}).HasScope(model.ScopeOrchestratorManage))
	assert.False(t, (&model.Token{Role: model.KeyProjectManager, RunID: "r1", Scopes: allScopes}).HasScope(model.ScopeOrchestratorManage))
}
