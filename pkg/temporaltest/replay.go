package temporaltest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"

	enumspb "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
)

// ErrStuck means that workflows started by an older version cannot go on with
// the code as it is now.
var ErrStuck = errors.New("a workflow that runs during the deploy would get stuck")

// errForeign means that a history was not made by Record.
var errForeign = errors.New("the history was not made by the recorder, it may hold real data: record it with invented data")

var identities = regexp.MustCompile(`"identity":\s*"([^"]*)"`)

// Load reads a stored history. It takes only those that Record made: one saved
// from a real server holds real data.
func Load(file string) (*historypb.History, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read a stored history: %w", err)
	}
	found := identities.FindAllSubmatch(data, -1)
	if len(found) == 0 {
		return nil, fmt.Errorf("%s: %w", file, errForeign)
	}
	for _, m := range found {
		if string(m[1]) != recorder {
			return nil, fmt.Errorf("%s: %w", file, errForeign)
		}
	}
	history, err := client.HistoryFromJSON(bytes.NewReader(data), client.HistoryJSONOptions{})
	if err != nil {
		return nil, fmt.Errorf("read the stored history %s: %w", file, err)
	}
	return history, nil
}

// WorkflowOf names the workflow of a history.
func WorkflowOf(h *historypb.History) string {
	if len(h.GetEvents()) == 0 {
		return ""
	}
	return h.GetEvents()[0].GetWorkflowExecutionStartedEventAttributes().GetWorkflowType().GetName()
}

// Replay runs the workflow of a stored history again with the code that
// register gives, as a new waiter does with the workflows it finds running.
// ErrStuck says that this code asks for other steps than the recorded ones.
func Replay(register func(worker.Worker), file string) error {
	history, err := Load(file)
	if err != nil {
		return err
	}
	return replayHistory(register, file, history)
}

// Orphans lists the activities of a stored history that register does not
// register under their full name. One that was scheduled before the deploy, or
// is tried again after it, would find nobody. The replay itself does not see
// it: the SDK compares only what follows the last dot of a name.
func Orphans(register func(worker.Worker), file string) ([]string, error) {
	history, err := Load(file)
	if err != nil {
		return nil, err
	}
	known := Registered(register).Activities
	var out []string
	for _, e := range history.GetEvents() {
		name := e.GetActivityTaskScheduledEventAttributes().GetActivityType().GetName()
		if name != "" && !slices.Contains(known, name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, nil
}

// Unnoticed lists the recorded activities and child workflows of a stored
// history that could have another name without Replay seeing it. There must be
// none: it shows that the replay compares every step up to the last.
func Unnoticed(register func(worker.Worker), file string) ([]string, error) {
	history, err := Load(file)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range history.GetEvents() {
		other, err := Load(file)
		if err != nil {
			return nil, err
		}
		e := other.GetEvents()[i]
		var step string
		if a := e.GetActivityTaskScheduledEventAttributes(); a != nil {
			step, a.ActivityType.Name = a.GetActivityType().GetName(), "another-step"
		} else if c := e.GetStartChildWorkflowExecutionInitiatedEventAttributes(); c != nil {
			step, c.WorkflowType.Name = c.GetWorkflowType().GetName(), "another-step"
		}
		if step == "" {
			continue
		}
		if err = replayHistory(register, file, other); err == nil {
			out = append(out, fmt.Sprintf("%s (event %d)", step, e.GetEventId()))
		} else if !errors.Is(err, ErrStuck) {
			return nil, err
		}
	}
	return out, nil
}

func replayHistory(register func(worker.Worker), file string, history *historypb.History) error {
	replayer, err := worker.NewWorkflowReplayerWithOptions(worker.WorkflowReplayerOptions{
		DisableDeadlockDetection: true, // it counts real time, see Limit
	})
	if err != nil {
		return fmt.Errorf("make a replayer: %w", err)
	}
	register(&Registry{to: replayer})
	name := WorkflowOf(history)
	history.Events = whileRunning(history.GetEvents())
	if err = replayer.ReplayWorkflowHistory(quiet{}, history); err != nil {
		return fmt.Errorf(`workflow %q, history %s: %w.
Keep the recorded steps for the workflows that run: put the change behind
workflow.GetVersion, then record a history of the new branch beside this one.
Do not edit or delete this history to make the test pass.
How: .claude/skills/temporal/SKILL.md, "Changing a workflow that may be running".
What the replay found: %w`, name, file, ErrStuck, err)
	}
	return nil
}

// whileRunning cuts a finished history before its last turn. A workflow found
// by a deploy has not ended, so another end is no fault: a step added after the
// last recorded one runs there as a new step. The start of that turn goes too:
// the SDK takes a history that ends with it as unfinished and does not compare
// the steps of the turn before.
func whileRunning(events []*historypb.HistoryEvent) []*historypb.HistoryEvent {
	switch events[len(events)-1].GetEventType() {
	case enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_COMPLETED, enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_FAILED,
		enumspb.EVENT_TYPE_WORKFLOW_EXECUTION_CONTINUED_AS_NEW:
	default:
		return events
	}
	for i := len(events) - 1; i > 0; i-- {
		if events[i].GetEventType() == enumspb.EVENT_TYPE_WORKFLOW_TASK_SCHEDULED {
			return events[:i]
		}
	}
	return events
}

// quiet drops the log of a replay: the error says what is wrong.
type quiet struct{}

func (quiet) Debug(string, ...any) {}
func (quiet) Info(string, ...any)  {}
func (quiet) Warn(string, ...any)  {}
func (quiet) Error(string, ...any) {}

var _ log.Logger = quiet{}
