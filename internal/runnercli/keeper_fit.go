package runnercli

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/proto"
)

// maxKeptField bounds, in characters, each name and id that a cut event keeps.
// Real ones are far shorter. JSON writes a character in 6 bytes at most, so
// all of them together stay well under the hub's limit.
const maxKeptField = 1024

// fitEvent returns e as it is when the hub takes it in one batch. The hub
// refuses a larger one, and a refused event ends the delivery of the whole
// session. Of an event over proto.MaxSessionEventBytes the hub shows only that
// it was cut, so a too large one goes out without its content: what the agent
// said, read or ran. Everything the hub counts or matches by stays; a name or
// an id that is itself too long is shortened.
func fitEvent(b proto.SessionBatch, e *agent.Event) (*agent.Event, error) {
	if ok, err := fits(b, e); ok || err != nil {
		return e, err
	}
	// Filler over the hub's limit for one event: it marks the event as cut, and
	// nobody can allow a request whose content is not shown.
	filler, err := json.Marshal(strings.Repeat(".", proto.MaxSessionEventBytes))
	if err != nil {
		return nil, fmt.Errorf("mark event as cut: %w", err)
	}
	out := withoutContent(e)
	out.Raw = filler
	if ok, err := fits(b, out); ok || err != nil {
		return out, err
	}
	// Not reached while withoutContent bounds every field. A field it misses
	// costs the details of one event, never the session.
	out = bareEvent(e)
	out.Raw = filler
	return out, nil
}

// fits measures the batch exactly as it is sent: b with this event.
func fits(b proto.SessionBatch, e *agent.Event) (bool, error) {
	b.Events = []agent.Event{*e}
	raw, err := json.Marshal(&b)
	if err != nil {
		return false, fmt.Errorf("measure event: %w", err)
	}
	return len(raw) <= proto.MaxSessionBatchBytes, nil
}

// bareEvent is what the hub needs to store an event and confirm it.
func bareEvent(e *agent.Event) *agent.Event {
	out := &agent.Event{Seq: e.Seq, Time: e.Time, Kind: agent.EventKind(clip(string(e.Kind), maxKeptField))}
	if e.Source != nil {
		src := *e.Source
		src.Keeper = fitID(src.Keeper)
		out.Source = &src
	}
	return out
}

func withoutContent(e *agent.Event) *agent.Event {
	out := bareEvent(e)
	out.Steer, out.Resumed, out.Detached = e.Steer, e.Resumed, e.Detached
	if e.Goal != nil {
		goal := *e.Goal
		goal.Method = agent.GoalMethod(clip(string(goal.Method), maxKeptField))
		out.Goal = &goal
	}
	if e.Agent != nil {
		out.Agent = &agent.AgentRef{ID: fitID(e.Agent.ID), ToolUseID: fitID(e.Agent.ToolUseID)}
	}
	if e.Tool != nil {
		out.Tool = &agent.ToolCall{ID: fitID(e.Tool.ID), Name: clip(e.Tool.Name, maxKeptField), IsError: e.Tool.IsError}
	}
	if a := e.Approval; a != nil {
		out.Approval = &agent.Approval{
			ID: fitID(a.ID), Tool: clip(a.Tool, maxKeptField), AgentID: fitID(a.AgentID), Outcome: clip(a.Outcome, maxKeptField),
		}
	}
	if e.Turn != nil {
		turn := *e.Turn
		turn.Text, turn.Model = "", clip(turn.Model, maxKeptField)
		out.Turn = &turn
	}
	if e.Task != nil {
		task := *e.Task
		task.Description, task.Summary = "", ""
		task.ID, task.ToolUseID, task.ParentID = fitID(task.ID), fitID(task.ToolUseID), fitID(task.ParentID)
		task.Agent, task.Status = clip(task.Agent, maxKeptField), clip(task.Status, maxKeptField)
		task.LastTool = clip(task.LastTool, maxKeptField)
		out.Task = &task
	}
	return out
}

// fitID replaces an id that is too long with its hash: two long ids stay
// different, and the same id is the same in every event that is cut.
func fitID(id string) string {
	if len(id) <= maxKeptField {
		return id
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(id)))
}
