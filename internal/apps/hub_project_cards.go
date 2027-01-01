package apps

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	orchhandlers "iamhero.dev/internal/orchestrator/handlers"
	pacehandlers "iamhero.dev/internal/pace/handlers"
	pacesvc "iamhero.dev/internal/pace/service"
	pacestore "iamhero.dev/internal/pace/storage"
	projectview "iamhero.dev/internal/project/handlers/view"
	projectsvc "iamhero.dev/internal/project/service"
	releasehandlers "iamhero.dev/internal/release/handlers"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/spend"
	spendhandlers "iamhero.dev/internal/spend/handlers"
	spendsvc "iamhero.dev/internal/spend/service"
	spendstore "iamhero.dev/internal/spend/storage"
	taskview "iamhero.dev/internal/task/handlers/view"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

var (
	_ taskview.DeferredTasks  = (*tasksvc.TaskService)(nil)
	_ taskview.HeldCandidates = (*tasksvc.TaskService)(nil)
	_ spendhandlers.DoneTasks = (*tasksvc.TaskService)(nil)
	// The project service must keep its pace limit setter, or the page goes away.
	_ projectview.PaceLimitSetter = (*projectsvc.ProjectService)(nil)
)

// registerProjectCards serves the cards of the project page that are built
// from its tasks: the ones on hold, the deferred ones, what the done ones cost, and what all of
// them cost over time.
//
// The task service interface does not have these reads, so the compiler
// checks them here: a renamed method must not make a card vanish unnoticed.
func registerProjectCards(protected fiber.Router, d *routeDeps) error {
	if deferred, ok := d.taskSvc.(taskview.DeferredTasks); ok {
		taskview.NewDeferredHandler(d.projSvc, deferred).RegisterRoutes(protected)
	}
	if held, ok := d.taskSvc.(taskview.HeldCandidates); ok {
		taskview.NewHeldHandler(d.projSvc, held, d.holds).RegisterRoutes(protected)
	}
	if done, ok := d.taskSvc.(spendhandlers.DoneTasks); ok {
		spendhandlers.NewProject(d.projSvc, done, d.spendTotals).RegisterRoutes(protected)
	}
	if d.paces != nil {
		pacehandlers.NewBlock(d.projSvc, d.paces).RegisterRoutes(protected)
	}
	releasehandlers.NewCard(d.releases, d.projSvc).RegisterRoutes(protected)
	releasehandlers.NewTask(d.releases, d.taskSvc, d.deliverySvc).RegisterRoutes(protected)
	spendhandlers.NewChart(d.projSvc, d.spendHours, d.searchQueries).RegisterRoutes(protected)
	if d.scans != nil {
		if err := d.scans(protected, d); err != nil {
			return err
		}
	}
	orch, err := d.orchestrator(d)
	if err != nil || orch == nil {
		return err
	}
	orchhandlers.New(orch, d.projSvc, d.handoffs, d.agentSessions.list).RegisterRoutes(protected)
	if d.runners != nil {
		d.runners.SetWokenBy(orchhandlers.Woken{Runs: orch})
	}
	return nil
}

// newSpendTotals sums what each of many tasks cost, from the same stored hours.
func newSpendTotals(ses *mg.Session, sessions agentevent.CoverageReader) spend.TotalReader {
	return spendsvc.NewTotals(runnerstore.NewRunStorage(ses), sessions, spendstore.NewHourStorage(ses))
}

// newTaskSpend reads what one task cost (task page, MCP get_task).
func newTaskSpend(ses *mg.Session, sessions agentevent.CoverageReader) (spend.Reader, error) {
	return spendsvc.New(runnerstore.NewRunStorage(ses), sessions, spendstore.NewHourStorage(ses))
}

// newSpendHours reads the hours the waiter stores (cmd/waiter/spend_hours.go).
func newSpendHours(ses *mg.Session) spend.HourReader { return spendstore.NewHourStorage(ses) }

// newEstimates reads the cost estimates the waiter counts (cmd/waiter/spend_hours.go).
func newEstimates(ses *mg.Session) spend.EstimateReader { return spendstore.NewEstimateStorage(ses) }

// registerSpendRows serves the "estimate" and "spend" rows of the task page.
func registerSpendRows(protected fiber.Router, d *routeDeps) {
	spendhandlers.New(d.taskSvc, d.spend).RegisterRoutes(protected)
	spendhandlers.NewEstimate(d.taskSvc, d.tierSvc, d.estimates).RegisterRoutes(protected)
}

// newPaces reads the daily pace counts for the pace card of the project page.
func newPaces(ses *mg.Session) *pacesvc.Reader { return pacesvc.NewReader(pacestore.New(ses)) }

// withPaceLimits turns on the pace limits page when the project service can store
// them (the compile-time check above keeps the real one able to).
func withPaceLimits(h *projectview.Handler, svc any) *projectview.Handler {
	if limits, ok := svc.(projectview.PaceLimitSetter); ok {
		h.WithPaceLimits(limits)
	}
	return h
}
