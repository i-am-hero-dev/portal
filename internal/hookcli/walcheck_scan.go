package hookcli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// minDeploy tells a deploy from a command that never got to it
// (`false && make deploy`): that one ends at once.
const minDeploy = 3 * time.Second

var teamReportRE = regexp.MustCompile(`(?i)(Story \d+(\.\d+)?|deployed|committed as|is (built|live))`)

// walEvent is something that belongs in the WAL.
type walEvent struct {
	at   time.Time
	what string
}

// bashCall is a command of the session that has a push, a merge or a deploy to run.
type bashCall struct {
	start               time.Time
	push, merge, deploy bool
}

// callResult is what the transcript says about how a command ended.
type callResult struct {
	end    time.Time
	failed bool
	pushed bool // the output of this very command shows a push
	noPush bool // git said in the output that it pushed nothing
	broken bool // make said in the output that a target failed
}

// event decides by what happened, not only by the text of the command. A push
// is one that git recorded while the command ran. The record does not say who
// pushed, and other sessions share the repo, so the command must also be one
// that pushes and must not have failed, unless its own output shows the push.
// A deploy leaves no record: it is a command with a `make deploy` that did not
// fail and took a while. It is looked at first: it ends after a push of the
// same command. Of several pushes the last counts, so none stays without an
// entry. A merge of a pull request leaves no record here either.
func (c bashCall) event(res callResult, pushes []time.Time) *walEvent {
	if c.deploy && !res.failed && !res.broken && res.end.Sub(c.start) >= minDeploy {
		return &walEvent{res.end, "deploy"}
	}
	if c.merge && !res.failed {
		return &walEvent{res.end, "merge"}
	}
	if c.push && (res.pushed || !res.failed && !res.noPush) {
		for _, p := range slices.Backward(pushes) { // whole seconds
			if !p.Before(c.start.Truncate(time.Second)) && !p.After(res.end) {
				return &walEvent{p, "push"}
			}
		}
	}
	return nil
}

// pushTimes returns when the repo of dir pushed to its main branch, from the
// reflog of the remote ones. A push of a work branch is a step on the way and
// has no entry of its own. Git writes it for every push that changed something, quiet
// ones too, and not for a dry run, a refused push or "up-to-date". Worktrees
// share it.
func pushTimes(ctx context.Context, dir string) []time.Time {
	isMain := map[string]bool{"main": true, "master": true}
	// "origin/trunk": what a clone calls the main branch of its remote.
	for ref := range strings.Lines(gitOut(ctx, dir, "for-each-ref", "--format=%(symref:lstrip=3)", "refs/remotes/*/HEAD")) {
		isMain[strings.TrimSpace(ref)] = true
	}
	var out []time.Time
	for line := range strings.Lines(gitOut(ctx, dir, "log", "-g", "--remotes", "--date=unix", "--format=%gd %gs")) {
		ref, ok := strings.CutSuffix(strings.TrimSpace(line), "} update by push")
		if !ok {
			continue
		}
		if _, branch, _ := strings.Cut(ref[:strings.LastIndex(ref, "@{")], "/"); !isMain[branch] {
			continue
		}
		if sec, err := strconv.ParseInt(ref[strings.LastIndex(ref, "{")+1:], 10, 64); err == nil {
			out = append(out, time.Unix(sec, 0).UTC())
		}
	}
	slices.SortFunc(out, time.Time.Compare) // the log goes branch by branch
	return out
}

// lastWALEvent returns the last event of the transcript, nil when it has none.
// dir is the repo whose pushes count.
func lastWALEvent(ctx context.Context, dir, path string) (*walEvent, error) {
	f, err := os.Open(path) //nolint:gosec // the transcript path Claude Code gives its hooks
	if err != nil {
		return nil, nil //nolint:nilerr,nilnil // no transcript, nothing to check
	}
	defer func() { _ = f.Close() }() // read only
	sc := walScan{pushes: pushTimes(ctx, dir), open: map[string]bashCall{}}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		line, rerr := r.ReadBytes('\n')
		sc.line(line)
		if errors.Is(rerr, io.EOF) {
			return sc.last, nil
		}
		if rerr != nil {
			return nil, rerr
		}
	}
}

// walScan reads a transcript line by line. open holds the commands that have
// not ended yet, by tool use id; one in the background stays there until the
// line that says how it ended.
type walScan struct {
	pushes []time.Time
	open   map[string]bashCall
	last   *walEvent
}

type transcriptBlock struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	ID    string `json:"id"`
	Input struct {
		Command string `json:"command"`
	} `json:"input"`
	ToolUseID string `json:"tool_use_id"`
	IsError   bool   `json:"is_error"`
}

// wanted keeps the scan cheap: transcripts reach hundreds of MB and most lines
// are not worth decoding.
func (s *walScan) wanted(line []byte) bool {
	if bytes.Contains(line, []byte(`"tool_use"`)) && (bytes.Contains(line, []byte("push")) || bytes.Contains(line, []byte("merge")) || bytes.Contains(line, []byte("deploy"))) {
		return true
	}
	for id := range s.open {
		if bytes.Contains(line, []byte(id)) {
			return true
		}
	}
	return bytes.Contains(line, []byte("teammate-message"))
}

func (s *walScan) line(line []byte) {
	head := line[:min(len(line), 200)]
	if bytes.Contains(head, []byte(`"type":"api-request`)) || !s.wanted(line) { // copies of what was sent to the model
		return
	}
	var l struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Operation string    `json:"operation"`
		Queued    string    `json:"content"`
		Message   struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Result json.RawMessage `json:"toolUseResult"`
	}
	if json.Unmarshal(line, &l) != nil {
		return
	}
	if l.Type == "queue-operation" && l.Operation == "enqueue" {
		if id, failed, ok := backgroundEnd(l.Queued); ok {
			s.end(id, callResult{end: l.Timestamp, failed: failed})
		}
		return
	}
	if l.Type != "user" && l.Type != "assistant" {
		return
	}
	var text string
	if json.Unmarshal(l.Message.Content, &text) == nil {
		if l.Type == "user" && isTeamReport(text) {
			s.last = &walEvent{l.Timestamp, "teammate report"}
		}
		return
	}
	// Each block is decoded on its own: one of an unknown shape must not hide the others.
	var blocks []json.RawMessage
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return
	}
	for _, raw := range blocks {
		var b transcriptBlock
		if json.Unmarshal(raw, &b) != nil {
			continue
		}
		switch {
		case b.Type == "tool_use":
			c := bashCall{l.Timestamp, runsPush(b.Input.Command), runsMerge(b.Input.Command), runsDeploy(b.Input.Command)}
			if c.push || c.merge || c.deploy {
				s.open[b.ID] = c
			}
		case b.Type == "tool_result":
			if _, waits := s.open[b.ToolUseID]; !waits {
				continue
			}
			if res, background := readResult(l.Result); !background {
				res.end, res.failed = l.Timestamp, b.IsError
				s.end(b.ToolUseID, res)
			}
		case b.Type == "text" && l.Type == "user" && isTeamReport(b.Text):
			s.last = &walEvent{l.Timestamp, "teammate report"}
		}
	}
}

// end takes the command off the list and keeps its event if it is the newest:
// a push in the background is reported after later ones.
func (s *walScan) end(id string, res callResult) {
	c, ok := s.open[id]
	if !ok {
		return
	}
	delete(s.open, id)
	if ev := c.event(res, s.pushes); ev != nil && (s.last == nil || !ev.at.Before(s.last.at)) {
		s.last = ev
	}
}

// isTeamReport: a teammate's closing message that names finished work.
func isTeamReport(s string) bool {
	return strings.Contains(s, "teammate-message") && strings.Contains(s, "idle_notification") && teamReportRE.MatchString(s)
}
