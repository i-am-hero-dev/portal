package faults

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// Mongo is a client of a real MongoDB whose writes can fail. The storages hold a
// *mongo.Collection, which nothing can stand in for, so the faults are made on the
// connection: the storage and the driver under it run as they do in production.
type Mongo struct {
	t       testing.TB
	session *mg.Session

	mu     sync.Mutex
	before []*rule[write]  // acts instead of the write
	lose   []*rule[write]  // acts instead of its answer
	after  []*rule[write]  // acts when it is answered
	going  map[int64]write // by request, until it ends
}

// write is one write command on a collection.
type write struct{ collection string }

// writeCommands are the commands that change documents.
var writeCommands = []string{"insert", "update", "delete", "findAndModify"}

// NewMongo connects to the database db. The connection ends with the test, and a
// fault that did not happen by then fails it. The URI has no TLS and no compression:
// the writes are read off the connection.
func NewMongo(t testing.TB, uri, db string) *Mongo {
	t.Helper()
	m := &Mongo{t: t, going: map[int64]write{}}
	// Without retries of the driver: with them it would hide a single fault on a
	// replica set, and the test would show nothing.
	client, err := mongo.Connect(options.Client().ApplyURI(uri).SetRetryWrites(false).SetDialer(&dialer{m: m}).
		SetMonitor(&event.CommandMonitor{Started: m.started, Succeeded: m.succeeded, Failed: m.failed}))
	if err != nil {
		t.Fatalf("connect mongo: %v", err)
	}
	t.Cleanup(func() {
		m.mu.Lock()
		unmet(t, "Mongo.Fail or Before", m.before)
		unmet(t, "Mongo.LoseAnswer", m.lose)
		unmet(t, "Mongo.After", m.after)
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Disconnect(ctx); err != nil {
			t.Errorf("disconnect mongo: %v", err)
		}
	})
	m.session = mg.NewSessionFromClient(client, db)
	return m
}

// Session is what a storage is created on.
func (m *Mongo) Session() *mg.Session { return m.session }

// Fail fails the nth write to the collection from now on, counted from 1: MongoDB
// never gets it. Each command counts, and a bulk write may send several. It happens
// once.
func (m *Mongo) Fail(collection string, n int) {
	m.t.Helper()
	m.add(&m.before, collection, n, func() error { return fmt.Errorf("%w: the write is not sent", ErrInjected) })
}

// LoseAnswer has MongoDB do the nth write to the collection, but the caller gets
// an error.
func (m *Mongo) LoseAnswer(collection string, n int) {
	m.t.Helper()
	m.add(&m.lose, collection, n, func() error { return fmt.Errorf("%w: the answer is lost", ErrInjected) })
}

// Before runs f once, before MongoDB gets the nth write to the collection, which then
// goes on. The connection waits for f: a test holds two writers at the same step.
func (m *Mongo) Before(collection string, n int, f func()) {
	m.t.Helper()
	m.add(&m.before, collection, n, func() error { f(); return nil })
}

// After runs f once, when the nth write to the collection is done. The write still
// succeeds for its caller. One that MongoDB refuses (a duplicate key) does not count.
func (m *Mongo) After(collection string, n int, f func()) {
	m.t.Helper()
	m.add(&m.after, collection, n, func() error { f(); return nil })
}

func (m *Mongo) add(to *[]*rule[write], collection string, n int, act func() error) {
	m.t.Helper()
	counted(m.t, n)
	m.mu.Lock()
	defer m.mu.Unlock()
	*to = append(*to, &rule[write]{left: n, match: func(w write) bool { return w.collection == collection }, act: act})
}

// fault counts a write and returns the error that it meets, nil for none.
func (m *Mongo) fault(rules *[]*rule[write], w write) error {
	m.mu.Lock()
	acts := due(*rules, w)
	m.mu.Unlock()
	for _, act := range acts {
		if err := act(); err != nil {
			return err
		}
	}
	return nil
}

// Going is how many writes have not ended: a test sees that none is left tracked.
func (m *Mongo) Going() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.going)
}
