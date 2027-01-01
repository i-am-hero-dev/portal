// Package live pushes "something changed" signals to open browser pages
// over Server-Sent Events, so cards refresh without polling (HERO-38).
//
// The signals carry no content, only a name and a task id: the page then
// re-fetches its own server-rendered fragment, so tenant scope, area limits
// and escaping stay where they already are. Hub is the in-process fan-out,
// Handler the HTTP stream, MapEvent the translation of domain events.
package live

import (
	"context"
	"errors"
	"sync"

	"go.uber.org/zap"
)

// Default limits. A stream is one open tab; the buffer only has to absorb a
// burst between two writes to the socket.
const (
	DefaultMaxPerTenant = 20
	DefaultBuffer       = 32
)

// ErrTooManyStreams is returned by Subscribe when the tenant already has the
// maximum number of open streams (a runaway reconnect loop must not exhaust
// the process).
var ErrTooManyStreams = errors.New("live: too many open streams for this tenant")

// ErrClosed is returned by Subscribe after Close.
var ErrClosed = errors.New("live: hub is closed")

// Message is one SSE event. Data is a task id or empty; never user text.
type Message struct {
	Event string
	Data  string
}

// Subscription is one open stream. Read C until Done is closed, then call
// Close (idempotent) to release the slot.
type Subscription struct {
	// C delivers messages in publish order.
	C    <-chan Message
	ch   chan Message
	done chan struct{}
	hub  *Hub
	tid  string
	// person is who reads the stream, when known; see Hub.SettingsList.
	person string
	once   sync.Once
	// dropOnce makes the "slow client dropped" signal fire once.
	dropOnce sync.Once
}

// Done is closed when the hub dropped this subscription (slow client or
// shutdown). The stream must then end; the browser reconnects and refreshes.
func (s *Subscription) Done() <-chan struct{} { return s.done }

// Close unsubscribes. Safe to call many times and after the hub closed.
func (s *Subscription) Close() {
	s.once.Do(func() {
		s.hub.remove(s)
	})
}

// drop ends the subscription from the hub side.
func (s *Subscription) drop() {
	s.dropOnce.Do(func() { close(s.done) })
}

// Hub fans messages out to the open streams of one tenant. All state sits
// behind one mutex; Publish never blocks on a client.
type Hub struct {
	mu     sync.Mutex
	subs   map[string]map[*Subscription]struct{} // tenant -> streams
	closed bool
	wg     sync.WaitGroup // one count per live Subscription
	max    int
	buf    int
	log    *zap.Logger
}

// NewHub creates a hub; non-positive limits fall back to the defaults.
func NewHub(maxPerTenant, buffer int, log *zap.Logger) *Hub {
	if maxPerTenant <= 0 {
		maxPerTenant = DefaultMaxPerTenant
	}
	if buffer <= 0 {
		buffer = DefaultBuffer
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &Hub{subs: map[string]map[*Subscription]struct{}{}, max: maxPerTenant, buf: buffer, log: log}
}

// Subscribe opens a stream for the tenant.
func (h *Hub) Subscribe(tenantID string) (*Subscription, error) {
	return h.SubscribeAs(tenantID, "")
}

// SubscribeAs opens a stream for person in the tenant.
func (h *Hub) SubscribeAs(tenantID, person string) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrClosed
	}
	if len(h.subs[tenantID]) >= h.max {
		return nil, ErrTooManyStreams
	}
	ch := make(chan Message, h.buf)
	s := &Subscription{C: ch, ch: ch, done: make(chan struct{}), hub: h, tid: tenantID, person: person}
	if h.subs[tenantID] == nil {
		h.subs[tenantID] = map[*Subscription]struct{}{}
	}
	h.subs[tenantID][s] = struct{}{}
	h.wg.Add(1)
	return s, nil
}

// remove forgets a subscription. Called once per subscription (Close).
func (h *Hub) remove(s *Subscription) {
	h.mu.Lock()
	delete(h.subs[s.tid], s)
	if len(h.subs[s.tid]) == 0 {
		delete(h.subs, s.tid)
	}
	h.mu.Unlock()
	h.wg.Done()
}

// Publish delivers msg to every open stream of the tenant and only to them.
// A stream whose buffer is full is dropped instead of waited for: one stuck
// tab must not delay the others, and its reconnect re-syncs the page.
func (h *Hub) Publish(tenantID string, msg Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[tenantID] {
		h.send(s, msg)
	}
}

// send needs h.mu.
func (h *Hub) send(s *Subscription, msg Message) {
	select {
	case s.ch <- msg:
	default:
		h.log.Debug("live: dropping slow stream", zap.String("event", msg.Event))
		s.drop()
	}
}

// Close stops accepting streams, ends the open ones and waits until their
// handlers have returned or ctx expires (the shutdown timeout).
func (h *Hub) Close(ctx context.Context) error {
	h.mu.Lock()
	h.closed = true
	for _, set := range h.subs {
		for s := range set {
			s.drop()
		}
	}
	h.mu.Unlock()

	idle := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(idle)
	}()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SessionChanged sends only a task ID. A scoped read supplies the events.
func (h *Hub) SessionChanged(tenantID, taskID string) {
	h.Publish(tenantID, Message{Event: EventSessionChanged, Data: taskID})
}

// RunLogChanged announces that a run of the task stored new output (HERO-167).
func (h *Hub) RunLogChanged(tenantID, taskID string) {
	h.Publish(tenantID, Message{Event: EventRunLog, Data: taskID})
}

// RunChanged announces that an agent run of the task changed (state,
// delivery, files); it implements the run service's notifier.
func (h *Hub) RunChanged(tenantID, taskID string) {
	h.Publish(tenantID, Message{Event: EventRunChanged, Data: taskID})
	// A run that starts or stops waiting for the owner changes the review
	// badge in the sidebar, which listens for gtd-changed.
	h.Publish(tenantID, Message{Event: EventGTDChanged})
}

// AgentActivity announces that a bound agent session stored a new event for
// the task. It implements agentevent.ActivityNotifier.
func (h *Hub) AgentActivity(tenantID, taskID string) {
	h.Publish(tenantID, Message{Event: EventAgentActivity, Data: taskID})
}
