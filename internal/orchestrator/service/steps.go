package service

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logmask"
	"iamhero.dev/pkg/promptfence"
	"iamhero.dev/pkg/taskkey"
)

const (
	// ownTools begins the names of iamhero's tools in a session.
	ownTools    = "mcp__iamhero__"
	maxStepText = 300 // characters
)

// ReadingTools of those that an orchestrator run may call change nothing: only
// their errors are kept.
var ReadingTools = map[string]bool{
	"guide": true, "get_project": true, "list_tasks": true, "search_tasks": true, "get_task": true, "list_verdicts": true,
	"review_history": true, "list_sessions": true, "work_in_flight": true, "wal_read": true, "release_candidate": true, "release_status": true,
}

// stepsOf reads the calls of a session that changed something in iamhero and
// those that were refused, the oldest first. lost: a call or its answer is not
// there, or cannot be read, so the session may have done more.
func stepsOf(events []runnermodel.SessionEvent) (steps []model.Step, lost bool) {
	calls, answers, lost := callsOf(events)
	for i := range calls {
		call, answer := calls[i].Tool, answers[calls[i].Tool.ID]
		tool, own := strings.CutPrefix(call.Name, ownTools)
		if !own || answer == nil {
			continue
		}
		if step := stepOf(tool, call.Input, answer); step != nil {
			// The answer alone says which task was created or which mark is gone.
			if step.Error == "" && (tool == "create_task" && step.TaskKey == "" || tool == "clear_mark" && step.SHA == "") {
				lost = true
			}
			step.At = calls[i].Time.UTC()
			steps = append(steps, *step)
		}
	}
	return steps, lost
}

// stepIn are the fields of a call that the log shows; those of its answer are
// runnermodel.AnswerFacts.
type stepIn struct {
	TaskKey   string `json:"task_key"`
	SessionID string `json:"session_id"`
	Reviewer  string `json:"reviewer"`
	SHA       string `json:"sha"`
	Note      string `json:"note"`
	Reason    string `json:"reason"`
	Title     string `json:"title"`
	Questions []struct {
		ID   string `json:"id"` // of an open one that it answers
		Text string `json:"text"`
	} `json:"questions"`
}

// stepOf returns nil for a call that has no place in the log.
func stepOf(tool string, input json.RawMessage, answer *agent.ToolCall) *model.Step {
	step := &model.Step{Tool: stepText(tool)}
	if answer.IsError {
		if step.Error = stepText(answer.Output); step.Error == "" {
			step.Error = "no reason was given"
		}
	} else if ReadingTools[tool] {
		return nil
	}
	var in stepIn
	if json.Unmarshal(input, &in) != nil {
		return step // an input of another shape was refused, and the error says so
	}
	if taskkey.Valid(in.TaskKey) {
		step.TaskKey = in.TaskKey
	}
	step.SHA = stepText(in.SHA)
	step.Note = stepText(firstText(in.Note, in.Reason, in.Title))
	if len(in.Questions) > 0 {
		step.Note = stepText(firstText(in.Questions[0].Text, in.Questions[0].ID))
	}
	step.Who, step.SessionID = stepText(firstText(in.Reviewer, in.SessionID)), strings.TrimSpace(in.SessionID)
	var out runnermodel.AnswerFacts
	if step.Error != "" || json.Unmarshal([]byte(answer.Output), &out) != nil {
		return step
	}
	if tool == "create_task" {
		step.TaskKey = out.Task.Key
	}
	step.Who = firstText(stepText(out.Assignment.SessionName), step.Who)
	if tool == "clear_mark" { // the call gives no reason, the mark says what it was for
		step.SHA, step.Note = stepText(out.Mark.SHA), stepText("the "+out.Mark.Kind+" was: "+out.Mark.Reason)
	}
	return step
}

func firstText(texts ...string) string {
	for _, t := range texts {
		if t != "" {
			return t
		}
	}
	return ""
}

// stepText is one line without credentials, cut to a length a card can show.
func stepText(s string) string { return oneLine(s, maxStepText) }

func oneLine(s string, most int) string {
	s = logmask.New().Text(promptfence.OneLine(strings.ToValidUTF8(s, "")))
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most-1]) + "…"
}
