package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// HeadAt is the time of the last change of the head, whichever way it was told.
func TestHeadAt(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 12, m, 0, 0, time.UTC) }
	d := &Delivery{TaskKey: "DEMO-1"}
	event := func(head string, m int) {
		p := PR{Repo: "acme/shop", Number: 7, Branch: "hero/DEMO-1", State: PROpen, HeadSHA: head, At: at(m)}
		d.FollowPR(&p, &HeadEvent{Repo: p.Repo, Head: head, Opened: m == 0, At: p.At})
	}
	push := func(before, head string, m int) {
		d.PushOwn(&HeadEvent{Repo: "acme/shop", Before: before, Head: head, At: at(m)})
	}
	event("a", 0)
	pr := d.FindPR("acme/shop", 7)
	assert.Zero(t, pr.HeadAt, "opened is no push")
	push("a", "b", 1)
	assert.Equal(t, at(1), pr.HeadAt)
	push("a", "b", 2)
	event("b", 3)
	assert.Equal(t, at(1), pr.HeadAt, "told again")
	push("b", "a", 4)
	assert.Equal(t, at(4), pr.HeadAt, "back at an earlier one")
	require.NoError(t, d.Confirm(pr, pr.ReadAs(Live{SHA: "c", State: PROpen}, true), at(5)))
	assert.Equal(t, at(5), pr.HeadAt, "a push that nobody told of")
	require.ErrorIs(t, d.Confirm(pr, pr.ReadAs(pr.Live(), true), at(6)), ErrUnchanged)
	assert.Equal(t, at(5), pr.HeadAt)
	pr.State = PRClosed
	require.NoError(t, d.Confirm(pr, pr.ReadAs(Live{SHA: "c", State: PROpen}, true), at(7)))
	assert.Equal(t, at(7), pr.HeadAt, "a push while it was closed was told to nobody")

	late := &Delivery{TaskKey: "DEMO-1"}
	p := PR{Repo: "acme/shop", Number: 7, Branch: "hero/DEMO-1", State: PROpen, HeadSHA: "b", At: at(8)}
	late.FollowPR(&p, &HeadEvent{Repo: p.Repo, Before: "a", Head: "b", At: p.At})
	assert.Equal(t, at(8), late.PRs[0].HeadAt, "its opening was never told")
}
