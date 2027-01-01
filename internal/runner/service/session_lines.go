package service

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"

	event "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/secretmark"
)

// sessionLines turns stored events into the lines of the page: the pieces of a
// message become one event, and events that say nothing are left out.
type sessionLines struct {
	run     *model.Run
	stored  map[int64][]model.MissingEvents
	rows    []model.SessionEvent
	missing map[int64][]model.MissingEvents
	// The message being put together. It keeps the key of its first piece, so
	// it is the same line of the page while it grows.
	open  bool
	row   model.SessionEvent
	first agent.Event
	text  strings.Builder
	count int
	holes []model.MissingEvents // before the next line
}

// joinLines replaces the events of p by the last lines of the page.
func joinLines(run *model.Run, p *model.SessionPage) error {
	l := &sessionLines{run: run, stored: p.Missing, missing: map[int64][]model.MissingEvents{}}
	// Half a message is left out: with its beginning it would be another line.
	middle := p.Cut && len(p.Rows) > 0 && p.Rows[0].Piece(run)
	for i := range p.Rows {
		if err := l.add(&p.Rows[i]); err != nil {
			return err
		}
	}
	if err := l.close(); err != nil {
		return err
	}
	if middle {
		l.rows = l.rows[1:]
	}
	if len(l.rows) > SessionWindow {
		l.rows = l.rows[len(l.rows)-SessionWindow:]
	}
	p.Rows, p.Missing = l.rows, l.missing
	return nil
}

func (l *sessionLines) add(e *model.SessionEvent) error {
	holes := l.stored[e.Seq]
	var ev agent.Event
	piece := e.Piece(l.run)
	if (piece || e.Quiet()) && !e.Truncated && json.Unmarshal([]byte(e.Payload), &ev) != nil {
		piece = false // shown as an event that cannot be read
	} else if e.Quiet() && !e.Truncated && ev.Err == "" && ev.Text == "" {
		l.holes = append(l.holes, holes...)
		return l.close()
	}
	if piece && l.open && len(holes) == 0 {
		l.row.Seq = e.Seq
		l.count++
		if e.Skipped {
			l.text.WriteString(" …")
		} else {
			l.text.WriteString(ev.Text)
		}
		return nil
	}
	if err := l.close(); err != nil {
		return err
	}
	l.holes = append(l.holes, holes...)
	l.open, l.row, l.first, l.count = true, *e, ev, 1
	l.text.WriteString(ev.Text)
	if !piece {
		return l.close()
	}
	return nil
}

// close ends the message being put together and makes it a line.
func (l *sessionLines) close() error {
	if !l.open {
		return nil
	}
	if l.count > 1 {
		// Each piece was cleaned alone when it was stored. A secret that came
		// in two pieces is whole only here.
		l.first.Text = event.Redact(secretmark.Mask(l.text.String(), l.run.SecretMarks))
		raw, err := json.Marshal(&l.first)
		if err != nil {
			return fmt.Errorf("join session message: %w", err)
		}
		l.row.Payload = string(raw)
	}
	if len(l.holes) > 0 {
		l.missing[l.row.Seq] = l.holes
	}
	l.rows = append(l.rows, l.row)
	l.open, l.holes = false, nil
	l.text.Reset()
	return nil
}
