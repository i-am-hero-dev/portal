//go:build integration

package storage_test

import (
	"sync"
	"testing"
	"time"
)

// meeting holds its first caller until a second one arrives; later ones pass.
type meeting struct {
	t    *testing.T
	mu   sync.Mutex
	n    int
	both chan struct{}
}

func meet(t *testing.T) *meeting { return &meeting{t: t, both: make(chan struct{})} }

func (m *meeting) wait() {
	m.mu.Lock()
	m.n++
	if m.n == 2 {
		close(m.both)
	}
	m.mu.Unlock()
	select {
	case <-m.both:
	case <-time.After(5 * time.Second):
		m.t.Error("the second worker never came")
	}
}

func (m *meeting) arrived() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n
}
