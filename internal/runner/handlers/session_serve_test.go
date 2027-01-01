package handlers_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	auditmodel "iamhero.dev/internal/audit/model"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
)

// serve builds the hub's session handlers and services over the mocked stores.
func (a *approvalEnv) serve(t *testing.T, rules []string, extra []func(*handlers.Handler, *approvalEnv)) {
	t.Helper()
	defaults, projects := projectRules(t, a.sessionMocks, rules)
	audit := svcmocks.NewAuditor(t)
	audit.EXPECT().Insert(forAlice(), mock.MatchedBy(func(e *auditmodel.Audit) bool { return e.ObjectID == a.runID.Hex() })).
		Run(a.keepAudit).Return().Maybe()
	a.env, a.tasks = runEnvOn(t, newRunStore(t), nil, nil, []func(*handlers.Handler){func(h *handlers.Handler) {
		lookup := lateTasks(t, &a.tasks)
		approvals := &service.SessionApprovals{
			Runs: lastRuns, Store: a.approvals, Tasks: lookup, Audit: audit,
			Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/shop"}, nil },
			Rules: service.NewRunDefaults(defaults, projects, lookup, nil),
		}
		h.SetSessionEvents(service.SessionEvents{Runs: lastRuns, Store: a.publish})
		h.SetSessionApprovals(approvals)
		h.SetSessionCommands(&service.SessionCommands{Runs: lastRuns, Store: a.commands, Tasks: lookup, Runners: a.machines, Audit: audit})
		h.SetSessionReader(service.SessionReader{Runners: a.machines, Runs: lastRuns, Tasks: lookup, Store: a.view, Approvals: approvals})
		for _, f := range extra {
			f(h, a)
		}
	}})
}
