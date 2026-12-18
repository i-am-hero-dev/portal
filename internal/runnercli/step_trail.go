package runnercli

import (
	"fmt"
	"slices"
	"sync"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// stepTrail records each pass through a pipeline node as data (name, try,
// status, times, a short result). Every report sends the whole trail, so a
// lost report loses nothing and the hub simply stores the latest list. The
// trail is written by the pipeline's goroutine and read by the heartbeat's,
// hence the lock.
type stepTrail struct {
	mu    sync.Mutex
	steps []model.RunStep
}

// begin starts a pass through node name; its try is one more than the
// passes the node had so far.
func (t *stepTrail) begin(name string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	try := 1
	for _, s := range t.steps {
		if s.Name == name {
			try++
		}
	}
	if len(t.steps) >= model.MaxRunSteps {
		return // the graph's step cap is far below; never grow past what the hub takes
	}
	t.steps = append(t.steps, model.RunStep{Name: name, Try: try, Status: model.StepRunning, StartedAt: utc.Now()})
}

// end closes the newest pass with its status and a short result.
func (t *stepTrail) end(ok bool, result string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.steps) == 0 {
		return
	}
	s := &t.steps[len(t.steps)-1]
	if s.Status != model.StepRunning {
		return
	}
	now := utc.Now()
	s.Status, s.EndedAt, s.Result = model.StepFailed, &now, result
	if ok {
		s.Status = model.StepOK
	}
}

// closeOpen ends a pass still running when the run ends (stopped, the hub
// ended it, the runner shut down), so the page does not show it running.
func (t *stepTrail) closeOpen(result string) {
	t.end(false, result)
}

// list is a copy for a report.
func (t *stepTrail) list() []model.RunStep {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.steps)
}

// Short results the runner writes for its nodes.
func agentResult(exit int) string { return fmt.Sprintf("exit %d", exit) }

func verifyResult(res VerifyResult) string {
	if res.Pass {
		return "green"
	}
	return fmt.Sprintf("%d error(s)", res.Errors)
}
