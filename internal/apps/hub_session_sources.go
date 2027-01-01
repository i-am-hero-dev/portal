// Package apps — hub_session_sources.go puts the Sessions list and board
// together from what they read, so they can be wired without a database.
package apps

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventsvc "iamhero.dev/internal/agentevent/service"
	agentmsghandlers "iamhero.dev/internal/agentmsg/handlers"
	runnermodel "iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
)

// sessionStore is what the Sessions pages and the hook channel need of the hooked sessions.
type sessionStore interface {
	agentevent.RecentSessionStorage
	agentevent.BoardStorage
	eventsvc.RouteLister
	agentmsghandlers.Sessions
}

// activeRunners lists the tenant's runners that are not revoked.
type activeRunners interface {
	FindActive(ctx context.Context) ([]*runnermodel.Runner, error)
}

// sessionSources are the reads behind the Sessions page and the project's panel.
type sessionSources struct {
	events   sessionStore
	projects briefReader
	holds    agentevent.HoldReader
	runners  activeRunners
	roles    agentevent.SessionRoles
	runs     agentevent.HostedRuns
	calls    agentevent.HostedCalls
	weeks    runnersvc.WeekCountStore
	keys     eventsvc.KeyRights
}

// assembleSessions builds the list and the board on src; without a list they stay off.
func assembleSessions(src *sessionSources, log *zap.Logger) *sessionDeps {
	d := &sessionDeps{
		pages: src.events, projects: briefProjects{src.projects}, runs: runSessions{store: src.runs},
		weeks: runnersvc.NewWeekCounts(src.weeks), machines: tenantRunnersSeen{src.runners},
	}
	list, err := eventsvc.NewSessionList(src.events, nil)
	if err != nil {
		log.Error("sessions list disabled", zap.Error(err))
		return d
	}
	d.list = list.WithLimits(projectStuckLimits{src.projects}).WithHolds(src.holds).WithMachines(d.machines).WithProjects(src.events, log).WithKeys(src.keys)
	d.board = &eventsvc.SessionBoard{
		List: d.list, Store: src.events, Roles: src.roles, Keys: projectKeys{src.projects}, Runs: src.runs, Calls: src.calls,
	}
	return d
}
