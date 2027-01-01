package mcpserver_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/pkg/errx"
)

const apitokenKeyManager = apitokenmodel.KeyProjectManager

var errDailyUp = errx.Validation("the daily limit can only be lowered here")

// asToken makes the calls come with tok.
func asToken(tok *apitokenmodel.Token) func(context.Context) context.Context {
	return func(ctx context.Context) context.Context { return tokenhandlers.WithToken(ctx, tok) }
}

func roleKey(role string) *apitokenmodel.Token {
	return &apitokenmodel.Token{ID: bson.NewObjectID(), Name: role, Role: role, Scopes: apitokenmodel.RoleScopes(role)}
}

func asKeyOf(role string) func(context.Context) context.Context { return asToken(roleKey(role)) }

// Nobody but the project manager's key reads or changes the orchestrator settings: not
// another role, not a key from before roles, not a run, whatever scopes are stored on it.
func TestMCP_OrchestratorTools_OnlyTheManager(t *testing.T) {
	r := newRig(t)
	all := append(apitokenmodel.RoleScopes(apitokenmodel.KeyProjectManager), apitokenmodel.ScopeTasksWork, apitokenmodel.ScopeTasksDispatch)
	run := func(role string) *apitokenmodel.Token {
		return &apitokenmodel.Token{
			RunID: "r1", RunRole: role, Role: apitokenmodel.KeyProjectManager, Scopes: all, TaskKey: "WORK-1", TaskID: r.work.ID.Hex(),
			ReviewKeys: []string{"WORK-1"}, ProjectKey: "WORK", ProjectID: r.project.ID.Hex(),
		}
	}
	callers := map[string]*apitokenmodel.Token{
		"old key":          {Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite, apitokenmodel.ScopeReleasesWrite}},
		"scope by hand":    {Scopes: all},
		"assistant":        {Purpose: apitoken.PurposeAssistant, Role: apitokenmodel.KeyProjectManager, Scopes: all},
		"work run":         run(""),
		"orchestrator run": run(apitokenmodel.RoleOrchestrator),
		"review run":       run(apitokenmodel.RoleReviewer),
	}
	for _, role := range []string{apitokenmodel.KeyDispatcher, apitokenmodel.KeyTechnicalLead, apitokenmodel.KeyExecutor} {
		callers[role] = roleKey(role)
	}
	who := mocks.NewOrchestrators(t) // nothing of it may be called
	r.serve(func(s *mcpserver.Server) { s.WithOrchestrators(who) })
	for name, tok := range callers {
		r.as = asToken(tok)
		for tool, args := range map[string]map[string]any{
			"orchestrator_settings": {"project_key": "WORK"},
			"update_orchestrator":   {"project_key": "WORK", "session_id": "codex-0199-ab"},
		} {
			assert.Regexp(t, "lacks the orchestrator:manage scope|may not call|cannot", r.refused(tool, args), name+" "+tool)
		}
	}
}

// runStarts is a runs service that can also start one.
type runStarts struct {
	*mocks.Runs
	*mocks.RunStarter
}

// Each role gets its own tools and is refused the others by the scope it lacks. The task of
// the calls is one the key does not see, so a tool that passes the scopes stops there.
func TestMCP_KeyRoles_WhatEachMayCall(t *testing.T) {
	r := newHandRig(t)
	r.hasNot("WORK-404")
	r.cfg.Runs = runStarts{mocks.NewRuns(t), mocks.NewRunStarter(t)}
	who := mocks.NewOrchestrators(t)
	r.serve(func(s *mcpserver.Server) { s.WithOrchestrators(who) })
	const key = "WORK-404"
	tools := map[string]map[string]any{
		"claim_task":      {"task_key": key},
		"release_task":    {"task_key": key},
		"report_progress": {"task_key": key, "summary": "half done"},
		"start_review":    {"task_key": key, "sha": handSHA, "reviewer": "Checker"},
		"end_review":      {"task_key": key, "review_id": "x"},
		"start_run":       {"task_key": key},
		"review_task":     {"task_key": key, "review_id": "x", "verdict": "ok", "summary": "fine"},
		"comment_task":    {"task_key": key, "body": "a note"},
		"get_task":        {"task_key": key},
	}
	may := map[string][]string{
		apitokenmodel.KeyProjectManager: {"comment_task", "get_task"},
		apitokenmodel.KeyDispatcher:     {"start_review", "end_review", "start_run", "comment_task", "get_task"},
		apitokenmodel.KeyTechnicalLead:  {"review_task", "get_task"},
		apitokenmodel.KeyExecutor:       {"claim_task", "release_task", "report_progress", "comment_task", "get_task"},
	}
	for role, own := range may {
		r.as = asKeyOf(role)
		for tool, args := range tools {
			text, failed := r.call(t, tool, args)
			assert.True(t, failed, "%s, %s: %s", role, tool, text)
			if slices.Contains(own, tool) {
				assert.Contains(t, text, "not found", "%s, %s", role, tool)
			} else {
				assert.Contains(t, text, "it is a key for the role", "%s, %s", role, tool)
			}
		}
	}
	// A key from before roles does all of it.
	r.as = asToken(&apitokenmodel.Token{Scopes: []string{apitokenmodel.ScopeTasksRead, apitokenmodel.ScopeTasksWrite}})
	for tool, args := range tools {
		text, _ := r.call(t, tool, args)
		assert.NotContains(t, text, "api token lacks", tool)
	}
}

// A technical lead answers a review only by its id, so that it cannot answer another's.
func TestMCP_TechnicalLeadNamesTheReview(t *testing.T) {
	h := newHandRig(t)
	h.work.ReviewHold = underReview(handSHA, "Codex")
	h.as = asKeyOf(apitokenmodel.KeyTechnicalLead)
	h.serve()
	assert.Contains(t, h.refused("review_task", map[string]any{"task_key": "WORK-1", "verdict": "ok", "summary": "fine"}), "pass its review_id")
}
