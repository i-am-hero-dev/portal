// Package codexrollout reads the token usage of Codex threads from the files
// Codex keeps on this machine (~/.codex/sessions/**/rollout-*.jsonl). Only
// numbers, times, ids and model names are taken out of them. The one text is the
// answer that ended a session's last turn (Thread.Answer): it is for this machine only.
package codexrollout

import (
	"bytes"
	"encoding/json"
	"time"
)

// Entry is the usage of one model request, in the fields the hub's
// transcript upload expects.
type Entry struct {
	At        string `json:"at"`
	Model     string `json:"model"`
	In        int64  `json:"in"`
	Out       int64  `json:"out"`
	CacheRead int64  `json:"cache_read"`
	Cache5m   int64  `json:"cache_5m"`
	// Sidechain marks a request of a subagent or reviewer thread.
	Sidechain bool `json:"sidechain,omitempty"`

	// id is the response id of a record, "" without one. It only serves to
	// count a request once per session (see merge) and never leaves here.
	id string
}

// tokens is a usage object as Codex writes it. Cached and cache-write tokens
// are part of input, reasoning is part of output.
type tokens struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Total      int64 `json:"total_tokens"`
}

func (t tokens) minus(o tokens) tokens {
	return tokens{
		Input: t.Input - o.Input, Cached: t.Cached - o.Cached, CacheWrite: t.CacheWrite - o.CacheWrite,
		Output: t.Output - o.Output, Total: t.Total - o.Total,
	}
}

func (t tokens) entry(at, model string) Entry {
	return Entry{
		At: at, Model: model, In: max(t.Input-t.Cached-t.CacheWrite, 0),
		Out: t.Output, CacheRead: t.Cached, Cache5m: t.CacheWrite,
	}
}

// line is the part of a rollout line that is read.
type line struct {
	At      string `json:"timestamp"`
	Type    string `json:"type"`
	Payload struct {
		Type       string `json:"type"`
		Model      string `json:"model"`
		ResponseID string `json:"response_id"`
		Usage      tokens `json:"usage"`
		Answer     string `json:"last_agent_message"`
		Info       *struct {
			Total tokens `json:"total_token_usage"`
			Last  tokens `json:"last_token_usage"`
		} `json:"info"`
		Limits *struct {
			Primary   *window `json:"primary"`
			Secondary *window `json:"secondary"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

// window is one limit window of the login, as each answer of the model reports it.
type window struct {
	Used     float64 `json:"used_percent"`
	ResetsAt int64   `json:"resets_at"` // unix seconds
}

// usage collects the requests of one rollout, line by line in file order.
//
// One token_usage_record is one request, and they are complete. token_count
// events are not: some repeat, some are lost, and a thread that starts from
// another one's compacted context begins with that thread's total. They are
// used only for a file without a single record (an older Codex).
type usage struct {
	records []Entry // may repeat a response id: merge drops those

	counts  []Entry
	model   string  // of the last turn_context
	total   *tokens // running total of the last token_count
	compact bool    // a compacted context came before the first total

	turn  turnState // of the last turn
	turns int       // how many were started
	said  string    // the answer that ended the last turn

	limitsAt string    // when the limits of the login were last told
	usedUp   time.Time // the reset they name, zero while a request still passes
}

type turnState int

const (
	noTurn turnState = iota
	turnRuns
	turnDone
	turnAborted
)

// marks are the line types worth decoding. A line without one of them is
// skipped unread: it holds the conversation and can be megabytes long.
var marks = [][]byte{[]byte(`"token_usage_record"`), []byte(`"token_count"`), []byte(`"turn_context"`), []byte(`"compacted"`),
	[]byte(`"task_started"`), []byte(`"task_complete"`), []byte(`"turn_aborted"`)}

func marked(raw []byte) bool {
	for _, m := range marks {
		if bytes.Contains(raw, m) {
			return true
		}
	}
	return false
}

func (u *usage) add(raw []byte) {
	var l line
	if !marked(raw) || json.Unmarshal(raw, &l) != nil {
		return
	}
	if l.Type == "event_msg" && l.Payload.Type == "token_count" && l.Payload.Limits != nil {
		u.limitsAt, u.usedUp = l.At, latestReset(l.Payload.Limits.Primary, l.Payload.Limits.Secondary)
	}
	switch {
	case l.Type == "token_usage_record":
		e := l.Payload.Usage.entry(l.At, l.Payload.Model)
		e.id = l.Payload.ResponseID
		u.records = append(u.records, e)
	case l.Type == "turn_context":
		u.model = l.Payload.Model
	case l.Type == "compacted":
		u.compact = u.compact || u.total == nil
	case l.Type == "event_msg" && l.Payload.Type == "token_count" && l.Payload.Info != nil:
		u.count(l.At, l.Payload.Info.Total, l.Payload.Info.Last)
	case l.Type == "event_msg":
		switch l.Payload.Type {
		case "task_started":
			u.turn, u.said = turnRuns, ""
			u.turns++
		case "task_complete":
			u.turn, u.said = turnDone, l.Payload.Answer
		case "turn_aborted":
			u.turn = turnAborted
		}
	}
}

// latestReset is when the last used-up window opens again.
func latestReset(windows ...*window) (at time.Time) {
	for _, w := range windows {
		if w == nil || w.Used < 100 || w.ResetsAt <= 0 {
			continue
		}
		if t := time.Unix(w.ResetsAt, 0).UTC(); t.After(at) {
			at = t
		}
	}
	return at
}

// count takes one token_count event: what the running total grew by. A total
// that did not move is a repeat or the snapshot after a compaction.
func (u *usage) count(at string, total, last tokens) {
	var delta tokens
	switch {
	case u.total == nil && u.compact: // the total of the thread this one came from
	case u.total == nil:
		delta = total
	case total.Total < u.total.Total: // started over
		delta = last
	default:
		delta = total.minus(*u.total)
	}
	u.total = &total
	if delta.Total > 0 {
		u.counts = append(u.counts, delta.entry(at, u.model))
	}
}

func (u *usage) entries() []Entry {
	if len(u.records) > 0 {
		return u.records
	}
	return u.counts
}
