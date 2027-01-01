package faults

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"slices"
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
)

// The part of the wire protocol that is needed to know a write: OP_MSG is a header
// of 16 bytes, 4 bytes of flags, the kind of the first section, and the command,
// whose first field is its name and the collection.
const (
	opMsg       = 2013
	opcodeAt    = 12
	kindAt      = 20
	commandAt   = 21
	kindCommand = 0
)

// writeOf reads a message to MongoDB; ok is false when it is no write.
func writeOf(msg []byte) (w write, ok bool) {
	if len(msg) <= commandAt || binary.LittleEndian.Uint32(msg[opcodeAt:]) != opMsg || msg[kindAt] != kindCommand {
		return write{}, false
	}
	return writeIn(bson.Raw(msg[commandAt:]))
}

func writeIn(command bson.Raw) (w write, ok bool) {
	first, err := command.IndexErr(0)
	if err != nil || !slices.Contains(writeCommands, first.Key()) {
		return write{}, false
	}
	w.collection, ok = first.Value().StringValueOK()
	return w, ok
}

// started keeps the write, which the event of its end does not have.
func (m *Mongo) started(_ context.Context, e *event.CommandStartedEvent) {
	if w, ok := writeIn(e.Command); ok {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.going[e.RequestID] = w
	}
}

func (m *Mongo) succeeded(_ context.Context, e *event.CommandSucceededEvent) {
	m.mu.Lock()
	w, ok := m.going[e.RequestID]
	delete(m.going, e.RequestID)
	m.mu.Unlock()
	if _, err := e.Reply.LookupErr("writeErrors"); !ok || err == nil {
		return // no write, or refused
	}
	if err := m.fault(&m.after, w); err != nil {
		m.t.Errorf("faults: Mongo.After: %v", err)
	}
}

// failed forgets a write that ended with an error, also one of a fault.
func (m *Mongo) failed(_ context.Context, e *event.CommandFailedEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.going, e.RequestID)
}

type dialer struct {
	net.Dialer
	m *Mongo
}

// DialContext implements options.ContextDialer.
func (d *dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	c, err := d.Dialer.DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &conn{Conn: c, m: d.m}, nil
}

// conn is one connection of the driver, which has one command at a time on it and
// writes it with one Write.
type conn struct {
	net.Conn
	m    *Mongo
	mu   sync.Mutex
	lost error // what the read of the answer returns
}

func (c *conn) Write(msg []byte) (int, error) {
	if w, ok := writeOf(msg); ok {
		if err := c.m.fault(&c.m.before, w); err != nil {
			return 0, errors.Join(err, c.Close())
		}
		if err := c.m.fault(&c.m.lose, w); err != nil {
			c.mu.Lock()
			c.lost = err
			c.mu.Unlock()
		}
	}
	return c.Conn.Write(msg)
}

func (c *conn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b) // MongoDB answers when the write is done
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lost == nil || err != nil {
		return n, err
	}
	return 0, errors.Join(c.lost, c.Close())
}
