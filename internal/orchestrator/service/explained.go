package service

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

const (
	keyPattern = `[A-Z][A-Z0-9]*-[0-9]+`
	keyOrLink  = `(?:` + keyPattern + `|\[` + keyPattern + `\]\([^()\s]*\))`
)

var (
	// reasonLine is a line of a WAL entry that gives the reason for one or more tasks:
	// "DEMO-4: waits for the deploy", also in a list, as a heading, bold or as a link. A key
	// anywhere else in the entry says nothing about its task.
	reasonLine = regexp.MustCompile("(?m)^[ \t]*(?:(?:[-*]|[0-9]+[.)]|#+)[ \t]+)?[*`]*(" + keyOrLink + "(?:,[ \t]*" + keyOrLink + ")*)[*`]*:[ \t*`]*[^\\s*`]")
	anyKey     = regexp.MustCompile(keyPattern)
	// linkTarget is the address of a link: nobody sees the keys in it.
	linkTarget = regexp.MustCompile(`\]\([^()\s]*\)`)
)

// explained are the keys of the tasks that a run changed or tried to change, commented on or
// asked about, and of those whose reason stands in its WAL entry. Reading a task is neither,
// nor is a link to it.
func explained(events []runnermodel.SessionEvent, steps []model.Step) map[string]bool {
	out := map[string]bool{}
	for i := range steps {
		if key := steps[i].TaskKey; key != "" && !ReadingTools[steps[i].Tool] { // a refused read is a step too
			out[key] = true
		}
	}
	calls, answers, _ := callsOf(events)
	for i := range calls {
		call := calls[i].Tool
		for _, line := range walLines(call, answers[call.ID]) {
			for _, key := range line.keys {
				out[key] = true
			}
		}
	}
	return out
}

// walLine is a line of a WAL entry that gives a reason, and the tasks it gives it for.
type walLine struct {
	text string
	keys []string
}

// walLines are the reason lines of the WAL entry that the call stored.
func walLines(call, answer *agent.ToolCall) []walLine {
	if call.Name != ownTools+"wal_append" || answer == nil || answer.IsError {
		return nil
	}
	var in struct {
		Body string `json:"body"`
	}
	if json.Unmarshal(call.Input, &in) != nil {
		return nil
	}
	var out []walLine
	for _, text := range strings.Split(strings.ReplaceAll(in.Body, "\r\n", "\n"), "\n") {
		if line := reasonLine.FindStringSubmatch(text); line != nil {
			out = append(out, walLine{text: text, keys: anyKey.FindAllString(linkTarget.ReplaceAllString(line[1], "]"), -1)})
		}
	}
	return out
}

// answering are the calls that can deal with an unanswered comment of their task.
var answering = map[string]bool{"start_review": true, "send_session_message": true, "ask_owner": true, "comment_task": true}

// missedComments are the comments of the unanswered reasons that no call of the run dealt
// with: neither one on the task that names the comment, nor a WAL line of the task with it.
func missedComments(woke []model.Reason, events []runnermodel.SessionEvent) []string {
	calls, answers, _ := callsOf(events)
	var out []string
	for _, r := range woke {
		dealt := func(c agent.Event) bool {
			answer := answers[c.Tool.ID]
			return deals(r, c.Tool, answer) || walNames(r, c.Tool, answer)
		}
		if r.Kind == model.EventUnanswered && !slices.ContainsFunc(calls, dealt) {
			out = append(out, r.Who)
		}
	}
	return out
}

// deals: the call worked, is about the task of the reason and is for its comment.
func deals(r model.Reason, call, answer *agent.ToolCall) bool {
	tool, own := strings.CutPrefix(call.Name, ownTools)
	var in struct {
		TaskKey   string `json:"task_key"`
		CommentID string `json:"comment_id"`
	}
	if !own || !answering[tool] || answer == nil || answer.IsError || json.Unmarshal(call.Input, &in) != nil {
		return false
	}
	// A restart is for the comment in its field; what else it says is a note.
	named := in.CommentID == r.Who || tool != "start_review" && bytes.Contains(call.Input, []byte(r.Who))
	return named && strings.EqualFold(in.TaskKey, r.TaskKey)
}

// walNames: a line of the stored WAL entry gives a reason for the task and names the comment.
func walNames(r model.Reason, call, answer *agent.ToolCall) bool {
	return slices.ContainsFunc(walLines(call, answer), func(l walLine) bool {
		return slices.Contains(l.keys, r.TaskKey) && strings.Contains(l.text, r.Who)
	})
}
