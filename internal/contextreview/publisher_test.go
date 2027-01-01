package contextreview_test

import (
	"context"
	"sync"

	eventmodel "iamhero.dev/internal/event/model"
)

// recordingPublisher keeps the events the reviewer announces.
type recordingPublisher struct {
	mu     sync.Mutex
	events []*eventmodel.Event
}

func (p *recordingPublisher) Publish(_ context.Context, e *eventmodel.Event) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, e)
	return nil
}

func (p *recordingPublisher) Close() error { return nil }

func (p *recordingPublisher) types() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, 0, len(p.events))
	for _, e := range p.events {
		out = append(out, e.EventType+"/"+e.TenantID)
	}
	return out
}
