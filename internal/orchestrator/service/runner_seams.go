package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
)

// The interfaces below name what the run domain asks for when it starts, leases
// and serves the session of an orchestrator. The tests of this package drive
// those runs on mocks, and mockery needs a named interface to generate from: one
// of them is anonymous in the run domain, and its mocks of the others are its own.
type (
	// MachineDefaults is runnersvc.Hosts.Defaults.
	MachineDefaults interface {
		ForProject(ctx context.Context, projectID bson.ObjectID) (*runnermodel.RunDefault, error)
	}
	// Machines is what a run is pinned to.
	Machines interface{ runnersvc.ActiveRunners }
	// RunAvailability says whether a task may be run.
	RunAvailability interface{ runnersvc.Availability }
	// RunAllowance counts the runs of the day.
	RunAllowance interface{ runnersvc.RunAllowance }
	// RunTokens makes the token of a run.
	RunTokens interface{ runnersvc.RunTokens }
	// RunTokenIDs lists the tokens of a run; the run domain looks for it on RunTokens.
	RunTokenIDs interface{ runnersvc.RunTokenIDs }
	// RunTicks sends the next message into a waiting session.
	RunTicks interface{ runnersvc.TickStore }
	// RunCommands keeps the commands of a session.
	RunCommands interface{ runnersvc.CommandStore }
	// RunEvents keeps the events of a session.
	RunEvents interface{ runnersvc.SessionStore }
	// RunGate says whether a queued run of an orchestrator may still start.
	RunGate interface{ runnersvc.OrchestratorGate }
)
