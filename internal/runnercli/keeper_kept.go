package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/i-am-hero-dev/agents/agent"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// keptFile holds the events that could not be sent, countedFile what the hub has of the
// usage of a Codex thread.
const (
	keptFile    = "unsent-events.json"
	countedFile = "counted-usage.json"
)

// keptEvents are what a Codex session could not send: its log ends with the runner, no
// keeper tells them again. GoesOn are the turn ends after which the session goes on.
type keptEvents struct {
	Events []agent.Event `json:"events"`
	GoesOn []int64       `json:"goesOn"`
	// Receipts are those of the messages whose kept text is masked, by event number.
	Receipts map[int64]string `json:"receipts,omitempty"`
}

type countedUsage struct {
	Thread  string            `json:"thread"`
	Counted []model.StepModel `json:"counted"`
}

// writeKeeper replaces a file of a run: a runner that dies here leaves the state before.
func (p *keeperPool) writeKeeper(run, name string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dir := keeperBase(p.data, run)
	path := filepath.Join(dir, name)
	if err = os.MkdirAll(dir, 0o700); err == nil {
		err = os.WriteFile(path+".new", raw, 0o600)
	}
	if err == nil {
		err = os.Rename(path+".new", path)
	}
	return err
}

// keepCounted makes the publisher of a Codex thread go on from the usage the hub has, also
// after a restart: Codex's files hold the sum of the whole thread.
func (p *keeperPool) keepCounted(pub *KeeperPublisher, thread string) {
	run := pub.run
	var saved countedUsage
	raw, err := os.ReadFile(filepath.Join(keeperBase(p.data, run), countedFile))
	if err == nil {
		err = json.Unmarshal(raw, &saved)
	}
	if err == nil && saved.Thread == thread {
		pub.counted = saved.Counted
	}
	pub.onCounted = func(counted []model.StepModel) {
		if err := p.writeKeeper(run, countedFile, countedUsage{thread, counted}); err != nil {
			p.log.Warn("a restart of the runner would count usage again", zap.String("run", run), zap.Error(err))
		}
	}
}

func (p *keeperPool) keptPath(run string) string {
	return filepath.Join(keeperBase(p.data, run), keptFile)
}

// keep adds the unconfirmed events of a Codex session to its file, masked. Another
// session's keeper has them in its journal.
func (p *keeperPool) keep(f *followed, pub *KeeperPublisher, events []agent.Event, goesOn []int64) error {
	if _, ok := f.session().(*hostedCodex); !ok {
		return nil
	}
	kept, err := p.readKept(f.run)
	if err != nil {
		return err
	}
	after := pub.confirmed
	if n := len(kept.Events); n > 0 {
		after = max(after, kept.Events[n-1].Seq)
	}
	for i := range events {
		if events[i].Seq <= after {
			continue
		}
		e, err := maskEvent(&events[i], pub.marks)
		if err != nil {
			return fmt.Errorf("mask event: %w", err)
		}
		c := *e
		if c.Kind == agent.EventAccepted && c.Text != events[i].Text {
			if kept.Receipts == nil {
				kept.Receipts = map[int64]string{}
			}
			kept.Receipts[c.Seq] = proto.TextID(events[i].Text)
		}
		c.Source = nil // of a journal that ends with this process
		kept.Events = append(kept.Events, c)
	}
	kept.GoesOn = append(kept.GoesOn, goesOn...)
	if len(kept.Events) == 0 {
		return nil
	}
	if err = p.writeKeeper(f.run, keptFile, &kept); err != nil {
		return fmt.Errorf("keep the unsent events: %w", err)
	}
	return nil
}

func (p *keeperPool) readKept(run string) (kept keptEvents, err error) {
	raw, err := os.ReadFile(p.keptPath(run))
	if errors.Is(err, os.ErrNotExist) {
		return kept, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &kept)
	}
	if err != nil {
		return kept, fmt.Errorf("read the unsent events: %w", err)
	}
	return kept, nil
}

// sendKept sends what an earlier runner process kept, before anything new of the session.
// With an error the file stays for the next try.
func (p *keeperPool) sendKept(ctx context.Context, f *followed, pub *KeeperPublisher) error {
	kept, err := p.readKept(f.run)
	if err != nil || len(kept.Events) == 0 {
		return err
	}
	old := *pub
	old.confirmed = 0
	sent := 0 // of kept.Events: a try goes on after the parts that the hub has
	err = retryDelivery(ctx, func() error {
		for sent < len(kept.Events) {
			rest := kept.Events[sent:]
			n := turnOf(rest)
			// The events of two runner processes need not follow on each other.
			if rest[0].Seq > old.confirmed+1 {
				old.confirmed = rest[0].Seq - 1
			}
			old.posted = max(old.posted, kept.Events[len(kept.Events)-1].Seq) // an answer may be lost
			old.goesOn = slices.Contains(kept.GoesOn, rest[n-1].Seq)
			if e := old.PublishAll(ctx, rest[:n]); e != nil {
				return e
			}
			sent += n
		}
		return nil
	})
	if errors.Is(err, agent.ErrGap) || runEnded(err) {
		p.log.Warn("events of an earlier runner are lost", zap.String("run", f.run), zap.Error(err))
		err = nil
	}
	if err != nil {
		return fmt.Errorf("send the kept events: %w", err)
	}
	pub.confirmed, pub.counted = max(pub.confirmed, old.confirmed), old.counted
	if err = os.Remove(p.keptPath(f.run)); err != nil {
		return fmt.Errorf("drop the kept events: %w", err)
	}
	return nil
}
