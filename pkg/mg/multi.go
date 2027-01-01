package mg

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Params holds the configuration for a single MongoDB session within a MultiSession.
type Params struct {
	Namespace string
	DSN       string
	DBName    string
}

// MultiSession manages multiple named MongoDB sessions.
type MultiSession struct {
	namespace map[string]*Session
	mu        sync.RWMutex
}

// NewMultiSession creates a MultiSession and initializes sessions from the given params.
func NewMultiSession(opts ...Params) *MultiSession {
	s := MultiSession{
		namespace: make(map[string]*Session),
	}

	for _, opt := range opts {
		s.Init(opt.Namespace, opt.DSN, opt.DBName)
	}

	return &s
}

// Get returns the session registered under the given key.
func (m *MultiSession) Get(key string) *Session {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.namespace[key]
}

// Init registers a new session builder under the given key.
func (m *MultiSession) Init(key string, dsn string, dbName string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.namespace[key] = NewSessionBuilder(dsn, dbName)
}

// ConnectAll connects all registered sessions.
func (m *MultiSession) ConnectAll(ctx context.Context) (*MultiSession, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for idx := range m.namespace {
		if err := m.namespace[idx].Connect(ctx); err != nil {
			return m, err
		}
	}

	return m, nil
}

// DisconnectAll disconnects all registered sessions.
func (m *MultiSession) DisconnectAll(ctx context.Context) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for idx := range m.namespace {
		session := m.namespace[idx]
		if session == nil {
			continue
		}
		client := session.Client()
		if client == nil {
			continue
		}
		if err := client.Disconnect(ctx); err != nil {
			fmt.Println(err)
		}
	}
}

// WithAppName sets the application name on all registered sessions.
func (m *MultiSession) WithAppName(appName string) *MultiSession {
	m.mu.Lock()
	defer m.mu.Unlock()

	for s := range m.namespace {
		m.namespace[s].WithAppName(appName)
	}

	return m
}

// WithConnectTimeout does what Session.WithConnectTimeout does, on all
// registered sessions.
func (m *MultiSession) WithConnectTimeout(timeout time.Duration) *MultiSession {
	m.mu.Lock()
	defer m.mu.Unlock()

	for s := range m.namespace {
		m.namespace[s].WithConnectTimeout(timeout)
	}

	return m
}
