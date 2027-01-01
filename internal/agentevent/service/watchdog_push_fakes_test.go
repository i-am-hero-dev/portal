package service

import (
	"context"
	"sync"
	"time"

	pushservice "iamhero.dev/internal/push/service"
)

// fixedLimits gives every project the same silence limit.
type fixedLimits time.Duration

func (l fixedLimits) Snapshot(context.Context) (func(string, string) time.Duration, error) {
	return func(string, string) time.Duration { return time.Duration(l) }, nil
}

type fakeOwners struct{}

func (fakeOwners) OwnerOf(context.Context, string) (string, error) { return "owner-1", nil }

// recordingPush counts the pushes. Like the real adapter it returns no error
// when there is nothing to deliver to: devices is how many devices the owner
// has, down how many of them refuse the push; fail makes the whole call error.
type recordingPush struct {
	mu      sync.Mutex
	sent    []pushservice.Payload
	fail    bool
	devices int
	down    int
	unknown int    // how many of down got the push without answering
	during  func() // runs while the push is under way
	calls   int
	to      string // who the last push was for
}

func (p *recordingPush) Enabled() bool { return true }

func (p *recordingPush) DeliverToUser(_ context.Context, user string, pl pushservice.Payload) (pushservice.Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.to = user
	if p.fail {
		return pushservice.Result{}, context.DeadlineExceeded
	}
	if p.during != nil {
		p.during()
	}
	res := pushservice.Result{Sent: p.devices - p.down, Failed: p.down, Unknown: p.unknown}
	if res.Sent > 0 {
		p.sent = append(p.sent, pl)
	}
	return res, nil
}
