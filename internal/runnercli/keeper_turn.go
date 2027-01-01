package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

// maxAnswerEnd bounds what goes to the hub of the agent's answer.
const maxAnswerEnd = 8 << 10

// endedTurn is the turn of an agent that stays. Seq is 0 until it is over.
type endedTurn struct {
	Seq  int64  `json:"seq"`
	Text string `json:"text"`
	// Read names the messages the agent took into it, see proto.CommandRequest.
	Read []string `json:"read"`
	// ReadAt are the events that Read came from, EndedBy is the one that set Seq and From
	// ended the turn before: a runner that restarts replays events, and those change nothing.
	ReadAt  []eventAt `json:"readAt,omitempty"`
	EndedBy eventAt   `json:"endedBy,omitzero"`
	From    eventAt   `json:"from,omitzero"`
}

// eventAt is where an event stands in its session. A keeper replays with new numbers of the
// host and the same source.
type eventAt struct {
	Seq    int64         `json:"seq"`
	Source *agent.Source `json:"source,omitempty"`
}

// notAfter reports that a is b or came before it.
func (a eventAt) notAfter(b eventAt) bool {
	if a.Source != nil && b.Source != nil && a.Source.Keeper == b.Source.Keeper {
		return a.Source.Seq < b.Source.Seq || a.Source.Seq == b.Source.Seq && a.Source.Part <= b.Source.Part
	}
	return a.Seq <= b.Seq
}

// noted reports an accepted event that the note already has, or one of an earlier turn.
func (t *endedTurn) noted(at eventAt) bool {
	same := func(b eventAt) bool { return at.notAfter(b) && b.notAfter(at) }
	full := len(t.ReadAt) == proto.MaxRead // the oldest were dropped
	return at.notAfter(t.From) || slices.ContainsFunc(t.ReadAt, same) || full && at.notAfter(t.ReadAt[0])
}

func turnNote(data, run string) string { return filepath.Join(keeperBase(data, run), "ended-turn") }

func (p *keeperPool) readTurn(run string) (turn endedTurn, err error) {
	raw, err := os.ReadFile(turnNote(p.data, run)) //nolint:gosec // a path of the runner's own
	if errors.Is(err, os.ErrNotExist) {
		return turn, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &turn)
	}
	if err != nil {
		return turn, fmt.Errorf("read the note of a turn: %w", err)
	}
	if turn.EndedBy.Seq == 0 {
		turn.EndedBy.Seq = turn.Seq // of a note from before EndedBy
	}
	return turn, nil
}

func (p *keeperPool) writeTurn(run string, turn *endedTurn) error {
	raw, err := json.Marshal(turn)
	if err == nil {
		err = os.WriteFile(turnNote(p.data, run), raw, 0o600)
	}
	if err != nil {
		return fmt.Errorf("keep the note of a turn: %w", err)
	}
	return nil
}

// noteTurn keeps what the agent read and the end of its turn on disk before the hub
// confirms the event: a runner that restarts right after that does not see it again.
func (p *keeperPool) noteTurn(f *followed, ev *agent.Event) error {
	if !f.stay {
		return nil
	}
	at := eventAt{ev.Seq, ev.Source}
	switch ev.Kind {
	case agent.EventAccepted:
		f.waits = false
		f.slot.take()
		turn, err := p.readTurn(f.run)
		if err != nil {
			return err
		}
		if turn.Seq > 0 && !at.notAfter(turn.EndedBy) {
			turn = endedTurn{From: turn.EndedBy} // a new one
		}
		if turn.noted(at) {
			return nil
		}
		id, ok := f.receipts[ev.Seq]
		if !ok {
			id = proto.TextID(ev.Text)
		}
		turn.Read, turn.ReadAt = append(turn.Read, id), append(turn.ReadAt, at)
		turn.Read = turn.Read[max(0, len(turn.Read)-proto.MaxRead):]
		turn.ReadAt = turn.ReadAt[max(0, len(turn.ReadAt)-proto.MaxRead):]
		return p.writeTurn(f.run, &turn)
	case agent.EventTurnEnd:
		if ev.Turn == nil || ev.Turn.IsError {
			return nil
		}
		turn, err := p.readTurn(f.run)
		if err != nil || at.notAfter(turn.From) || turn.Seq > 0 && at.notAfter(turn.EndedBy) {
			return err // told again
		}
		marks, err := p.secretMarks(f.run)
		if err != nil {
			return err
		}
		text := secretmark.Mask(ev.Turn.Text, marks)
		turn.Seq, turn.EndedBy, turn.Text = ev.Seq, at, strings.ToValidUTF8(text[max(0, len(text)-maxAnswerEnd):], "")
		return p.writeTurn(f.run, &turn)
	}
	return nil
}

// tellEndedTurn reports the noted turn, if there is one. The hub ignores a turn
// it was told of before.
func (p *keeperPool) tellEndedTurn(ctx context.Context, f *followed) error {
	if !f.stay {
		return nil
	}
	turn, err := p.readTurn(f.run)
	if err != nil || turn.Seq == 0 {
		return err
	}
	err = retryDelivery(ctx, func() error {
		// The hub counts the turn only for a message it knows the agent has read.
		if e := p.confirmCommands(ctx, f.run, f.id); e != nil {
			return e
		}
		call, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, e := p.commandExchange(call, f.run, f.id, &proto.CommandRequest{Op: proto.CommandIdle, Seq: turn.Seq, Text: turn.Text, Read: turn.Read})
		return e
	})
	f.waits = err == nil
	return err
}
