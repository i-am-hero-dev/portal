package apps

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// shutdownPhase orders what the hub does when it is told to stop. Fiber runs
// its pre-shutdown hooks first, then stops accepting and waits for the open
// requests, then runs the post-shutdown hooks. Each resource goes in the
// phase that is safe for it: a request that is still running may use Redis
// and the event publisher, so those close only after the requests are gone.
type shutdownPhase int

const (
	// phaseStopIntake runs before the server stops accepting: release the
	// long polls and streams that would keep the drain waiting, stop the
	// event consumers.
	phaseStopIntake shutdownPhase = iota
	// phaseFlush runs after the last request: persist what only lives in
	// Redis (the lastSeen stamps).
	phaseFlush
	// phaseClients closes what requests publish through: the event
	// publisher and the Temporal clients.
	phaseClients
	// phaseData closes Redis, last, when nothing uses it any more.
	phaseData
)

// shutdownStepTimeout bounds one step: a step that hangs is logged by name
// and shutdown goes on, so one stuck resource cannot hold back the rest.
const shutdownStepTimeout = 5 * time.Second

// shutdownStep is one named action of the plan.
type shutdownStep struct {
	phase shutdownPhase
	name  string
	fn    func() error
}

// shutdownPlan collects the steps of one hub and runs them in phase order,
// each exactly once. It replaces the loose OnPreShutdown hooks, which ran in
// the order the wiring happened to register them (Redis was closed before
// the lastSeen flush that needs it).
type shutdownPlan struct {
	log     *zap.Logger
	timeout time.Duration // per step; shutdownStepTimeout unless a test shortens it

	mu    sync.Mutex
	steps []shutdownStep
	// open are the requests being served right now, by a number, so that a
	// shutdown that passes its deadline can say what it was waiting for.
	open    map[uint64]openRequest
	nextReq uint64
	// unsafeToClose is set when the drain passed its deadline or a step hung:
	// something may still be using Redis, MongoDB or the clients, so they are
	// not closed. The process exit releases them.
	unsafeToClose bool
}

type openRequest struct{ what string }

// plans maps a hub to its plan, so the wiring functions (spread over many
// files, called from NewHub) can add steps without a new parameter each. The
// post-shutdown hook removes the entry.
var plans = struct {
	sync.Mutex
	byApp map[*fiber.App]*shutdownPlan
}{byApp: map[*fiber.App]*shutdownPlan{}}

// planFor returns the plan of app, creating it and hooking it into Fiber the
// first time.
func planFor(app *fiber.App, log *zap.Logger) *shutdownPlan {
	plans.Lock()
	defer plans.Unlock()
	if p, ok := plans.byApp[app]; ok {
		return p
	}
	p := &shutdownPlan{log: log.Named("shutdown"), timeout: shutdownStepTimeout, open: map[uint64]openRequest{}}
	plans.byApp[app] = p
	app.Hooks().OnPreShutdown(func() error {
		p.run(phaseStopIntake, phaseStopIntake)
		return nil
	})
	app.Hooks().OnPostShutdown(func(err error) error {
		if err != nil {
			p.logOpenRequests(err)
			p.markUnsafe()
		}
		p.run(phaseFlush, phaseData)
		plans.Lock()
		delete(plans.byApp, app)
		plans.Unlock()
		return nil
	})
	return p
}

// onShutdown adds a step to the hub's plan.
func onShutdown(app *fiber.App, log *zap.Logger, phase shutdownPhase, name string, fn func() error) {
	p := planFor(app, log)
	p.mu.Lock()
	p.steps = append(p.steps, shutdownStep{phase: phase, name: name, fn: fn})
	p.mu.Unlock()
}

// run executes the steps of the phases from..to in phase order (registration
// order inside a phase), each under the step timeout. A failing or stuck step
// is logged by name; the next one still runs.
func (p *shutdownPlan) run(from, to shutdownPhase) {
	p.mu.Lock()
	var todo []shutdownStep
	for _, s := range p.steps {
		if s.phase >= from && s.phase <= to {
			todo = append(todo, s)
		}
	}
	p.mu.Unlock()
	sort.SliceStable(todo, func(i, j int) bool { return todo[i].phase < todo[j].phase })
	for _, s := range todo {
		if s.phase >= phaseClients && p.isUnsafe() {
			p.log.Warn("not closing: a request or step is still running and may use it", zap.String("step", s.name))
			continue
		}
		p.runStep(s)
	}
}

func (p *shutdownPlan) runStep(s shutdownStep) {
	done := make(chan error, 1)
	go func() { done <- s.fn() }()
	timer := time.NewTimer(p.timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			p.log.Error("shutdown step failed", zap.String("step", s.name), zap.Error(err))
		}
	case <-timer.C:
		p.log.Error("shutdown step still running, moving on", zap.String("step", s.name), zap.Duration("after", p.timeout))
		p.markUnsafe()
	}
}

func (p *shutdownPlan) markUnsafe() {
	p.mu.Lock()
	p.unsafeToClose = true
	p.mu.Unlock()
}

func (p *shutdownPlan) isUnsafe() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.unsafeToClose
}

// track is a middleware that remembers the requests in flight. Only the first
// two path segments are kept, and a long segment (a link token) is cut, so the
// shutdown log never carries a secret.
func (p *shutdownPlan) track(c fiber.Ctx) error {
	p.mu.Lock()
	p.nextReq++
	id := p.nextReq
	p.open[id] = openRequest{what: c.Method() + " " + safePath(c.Path())}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.open, id)
		p.mu.Unlock()
	}()
	return c.Next()
}

// logOpenRequests says what the server was still serving when its shutdown
// deadline passed.
func (p *shutdownPlan) logOpenRequests(cause error) {
	p.mu.Lock()
	byWhat := map[string]int{}
	for _, r := range p.open {
		byWhat[r.what]++
	}
	p.mu.Unlock()
	fields := make([]zap.Field, 0, 2+len(byWhat))
	fields = append(fields, zap.Error(cause), zap.Int("kinds", len(byWhat)))
	for what, n := range byWhat {
		fields = append(fields, zap.Int(what, n))
	}
	p.log.Warn("shutdown did not drain: requests still open, closing anyway", fields...)
}

// safePath keeps the first two segments of a path, shortening long ones.
func safePath(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) > 2 {
		parts = parts[:2]
	}
	for i, s := range parts {
		if len(s) > 16 {
			parts[i] = ":id"
		}
	}
	return "/" + strings.Join(parts, "/")
}
