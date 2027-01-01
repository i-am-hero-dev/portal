package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/secretmark"
)

// SessionStore atomically publishes events and their confirmation.
type SessionStore interface {
	Publish(context.Context, *model.Run, []model.SessionEvent, model.SessionRange) (proto.SessionAck, error)
}

// SessionEvents limits ingestion to the runner holding the live run.
type SessionEvents struct {
	Runs   runner.RunStorage
	Store  SessionStore
	Notify interface{ SessionChanged(tenantID, taskID string) }
	// Priced is told of a run after the price of a turn is stored; nil = nobody is.
	Priced func(ctx context.Context, run *model.Run)
}

// Ingest validates host order before collapsing replays of a journal entry.
func (s SessionEvents) Ingest(ctx context.Context, rn *model.Runner, id string, b proto.SessionBatch) (proto.SessionAck, error) {
	var empty proto.SessionAck
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return empty, runner.ErrRunNotFound
	}
	if len(b.Events) == 0 || len(b.Events) > proto.MaxSessionEvents || b.LastSeq != b.Events[len(b.Events)-1].Seq {
		return empty, errx.Validation("invalid session batch")
	}
	run, err := s.Runs.Get(ctx, rn.TenantID, oid)
	if err != nil {
		return empty, err
	}
	if run.RunnerID == nil || *run.RunnerID != rn.ID || !model.IsLive(run.State) {
		return empty, runner.ErrRunNotFound
	}
	if err = runner.CheckLease(ctx, run); err != nil {
		return empty, err
	}
	if run.LeaseEpoch == 0 {
		return empty, runner.ErrStaleEpoch
	}
	// MongoDB unique multikey indexes only compare different documents.
	seen := make(map[string]bool)
	var prev int64
	rows := make([]model.SessionEvent, 0, len(b.Events))
	for i := range b.Events {
		e := &b.Events[i]
		if e.Seq <= prev {
			return empty, errx.Validation("invalid host sequence")
		}
		prev = e.Seq
		key := fmt.Sprintf("h:%d", e.Seq)
		if src := e.Source; src != nil {
			if src.Keeper == "" || src.Seq <= 0 || src.Part < 0 {
				return empty, errx.Validation("invalid journal source")
			}
			// Keep untrusted keeper names out of index keys and duplicate errors.
			key = fmt.Sprintf("k:%x:%d:%d", sha256.Sum256([]byte(src.Keeper)), src.Seq, src.Part)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		raw, encodeErr := json.Marshal(stored(e))
		if encodeErr != nil {
			return empty, fmt.Errorf("encode session event: %w", encodeErr)
		}
		if raw, encodeErr = secretmark.MaskJSON(raw, run.SecretMarks); encodeErr != nil {
			return empty, fmt.Errorf("mask session event: %w", encodeErr)
		}
		payload := event.CleanInput(string(raw), proto.MaxSessionEventBytes-len("…[truncated]"))
		var request string
		if e.Approval != nil {
			request = requestHash(e.Approval.ID)
		}
		var cost float64
		var by string
		if e.Kind == agent.EventTurnEnd && e.Turn != nil {
			cost, by = e.Turn.CostUSD, e.Turn.Model
		}
		// Numbers that cannot be true are left out, the event itself is kept.
		var used *model.TurnUsage
		closes := e.Kind == agent.EventTurnEnd || e.Kind == agent.EventExited
		if closes && i == len(b.Events)-1 && len(b.Usage) > 0 && model.ValidModels(b.Usage) {
			used, cost = &model.TurnUsage{Models: b.Usage, CostPartial: b.CostPartial}, model.SumUSD(b.Usage)
		}
		cut := strings.HasSuffix(payload, "…[truncated]")
		if cut && e.Kind == agent.EventToolResult {
			payload = shortAnswer(raw, payload)
		}
		var tool string
		if cut && e.Kind == agent.EventApprovalDone {
			payload = shortDone(raw, payload)
		}
		if cut && e.Kind == agent.EventApproval {
			tool = toolName(raw)
		}
		rows = append(rows, model.SessionEvent{Used: used, Kind: string(e.Kind), Cost: cost, Model: by, Request: request, Tool: tool, Steer: e.Steer, Goal: e.Goal, Key: key, Seq: e.Seq, Payload: payload, Truncated: cut})
	}
	first := b.Events[0].Seq
	span := model.SessionRange{First: first, Last: b.LastSeq}
	if b.LastSeq-first+1 != int64(len(b.Events)) {
		span.Positions = make([]int64, len(b.Events))
		for i := range b.Events {
			span.Positions[i] = b.Events[i].Seq
		}
	}
	ack, err := s.Store.Publish(ctx, run, rows, span)
	if err == nil && s.Notify != nil {
		s.Notify.SessionChanged(run.TenantID, run.TaskID.Hex())
	}
	if err == nil && s.Priced != nil && slices.ContainsFunc(rows, func(e model.SessionEvent) bool { return e.Cost > 0 }) { //nolint:gocritic // a batch is small
		s.Priced(ctx, run)
	}
	return ack, err
}

// stored is what of an event is kept. A provider message without a text or an error is read
// by nobody: its row stays for replay and paging, its content does not.
func stored(e *agent.Event) *agent.Event {
	if e.Kind != agent.EventOther || e.Text != "" || e.Err != "" {
		return e
	}
	return &agent.Event{Seq: e.Seq, Time: e.Time, Kind: e.Kind}
}

// maxCallID bounds the id that is kept of a cut answer, maxCutAnswer its text and
// maxAnswerFact each of its facts, in bytes.
const (
	maxCallID     = 1024
	maxCutAnswer  = 2048
	maxAnswerFact = 700
	maxToolName   = 200
)

// shortAnswer is the event of an answer that is too long: unlike cut JSON it still
// says which call was answered, whether it was refused, and its facts, or else the
// start of its text. raw is the masked event; cut is returned when it cannot be shortened.
func shortAnswer(raw []byte, cut string) string {
	var e agent.Event
	if json.Unmarshal(raw, &e) != nil || e.Tool == nil || len(e.Tool.ID) > maxCallID {
		return cut
	}
	short, err := json.Marshal(agent.Event{Seq: e.Seq, Time: e.Time, Kind: e.Kind, Tool: &agent.ToolCall{
		ID: e.Tool.ID, IsError: e.Tool.IsError, Output: shortOutput(e.Tool),
	}})
	if err != nil {
		return cut
	}
	return string(short)
}

// shortDone keeps of a long end of a request which tool it was and how it ended: a review
// without a verdict tells that. cut is returned when it cannot be shortened.
func shortDone(raw []byte, cut string) string {
	var e agent.Event
	if json.Unmarshal(raw, &e) != nil || e.Approval == nil || len(e.Approval.ID) > maxCallID {
		return cut
	}
	short, err := json.Marshal(agent.Event{Seq: e.Seq, Time: e.Time, Kind: e.Kind, Approval: &agent.Approval{
		ID: e.Approval.ID, Tool: e.Approval.Tool, Outcome: e.Approval.Outcome,
	}})
	if err != nil || len(short) > len(cut) {
		return cut
	}
	return string(short)
}

// toolName is the tool of a request whose event is too long to keep whole: the card shows the
// cut input, and a review without a verdict names the tool. raw is the masked event.
func toolName(raw []byte) string {
	var e agent.Event
	if json.Unmarshal(raw, &e) != nil || e.Approval == nil {
		return ""
	}
	return event.CleanField(e.Approval.Tool, maxToolName)
}

// shortOutput is valid JSON with the facts of the answer, or the start of a text
// that has none.
func shortOutput(answer *agent.ToolCall) string {
	var facts model.AnswerFacts
	if answer.IsError || json.Unmarshal([]byte(answer.Output), &facts) != nil || facts == (model.AnswerFacts{}) {
		return event.CleanInput(answer.Output, maxCutAnswer)
	}
	for _, fact := range []*string{&facts.Task.Key, &facts.Assignment.SessionName, &facts.Mark.Kind, &facts.Mark.SHA, &facts.Mark.Reason} {
		*fact = event.CleanField(*fact, maxAnswerFact)
	}
	short, err := json.Marshal(facts)
	if err != nil {
		return event.CleanInput(answer.Output, maxCutAnswer)
	}
	return string(short)
}
