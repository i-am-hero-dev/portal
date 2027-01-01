package live

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func recv(t *testing.T, s *Subscription) Message {
	t.Helper()
	select {
	case m := <-s.C:
		return m
	case <-time.After(15 * time.Second):
		require.FailNow(t, "no message received")
	}
	return Message{}
}

func TestHub_Publish_TenantIsolation(t *testing.T) {
	h := NewHub(0, 0, nil)
	a, err := h.Subscribe("tenant-a")
	require.NoError(t, err)
	b, err := h.Subscribe("tenant-b")
	require.NoError(t, err)

	h.Publish("tenant-a", Message{Event: EventGTDChanged})

	assert.Equal(t, EventGTDChanged, recv(t, a).Event)
	select {
	case m := <-b.C:
		require.FailNow(t, "other tenant received a message", "%+v", m)
	default:
	}
}

func TestHub_Publish_FansOutToEveryStreamOfTenant(t *testing.T) {
	h := NewHub(0, 0, nil)
	s1, _ := h.Subscribe("t")
	s2, _ := h.Subscribe("t")

	h.AgentActivity("t", "abc")

	assert.Equal(t, Message{Event: EventAgentActivity, Data: "abc"}, recv(t, s1))
	assert.Equal(t, Message{Event: EventAgentActivity, Data: "abc"}, recv(t, s2))
}

func TestHub_Publish_SlowClientIsDroppedOthersKeepGoing(t *testing.T) {
	h := NewHub(0, 2, nil)
	slow, _ := h.Subscribe("t")
	fast, _ := h.Subscribe("t")

	for i := 0; i < 3; i++ { // buffer is 2: the third publish overflows slow
		h.Publish("t", Message{Event: EventGTDChanged})
		recv(t, fast) // fast keeps draining
	}

	select {
	case <-slow.Done():
	default:
		require.FailNow(t, "slow stream was not dropped")
	}
	select {
	case <-fast.Done():
		require.FailNow(t, "fast stream must stay open")
	default:
	}
}

func TestHub_Unsubscribe_FreesSlotAndStopsDelivery(t *testing.T) {
	h := NewHub(1, 0, nil)
	s, err := h.Subscribe("t")
	require.NoError(t, err)
	_, err = h.Subscribe("t")
	require.ErrorIs(t, err, ErrTooManyStreams)

	s.Close()
	s.Close() // idempotent

	h.Publish("t", Message{Event: EventGTDChanged})
	assert.Empty(t, s.C)
	_, err = h.Subscribe("t")
	require.NoError(t, err, "the slot is free again")
}

func TestHub_MaxPerTenant_IsPerTenant(t *testing.T) {
	h := NewHub(1, 0, nil)
	_, err := h.Subscribe("a")
	require.NoError(t, err)
	_, err = h.Subscribe("b")
	require.NoError(t, err)
}

func TestHub_Close_EndsStreamsAndRejectsNewOnes(t *testing.T) {
	h := NewHub(0, 0, nil)
	s, _ := h.Subscribe("t")
	go func() { // the handler side: leaves when Done fires
		<-s.Done()
		s.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	require.NoError(t, h.Close(ctx))

	_, err := h.Subscribe("t")
	require.ErrorIs(t, err, ErrClosed)
}

func TestHub_Close_TimesOutOnStuckStream(t *testing.T) {
	h := NewHub(0, 0, nil)
	_, _ = h.Subscribe("t") // never Closed: a stuck handler

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, h.Close(ctx), context.DeadlineExceeded)
}

// Run with -race: concurrent subscribe/publish/close must be safe.
func TestHub_Concurrent(t *testing.T) {
	h := NewHub(100, 4, nil)
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			s, err := h.Subscribe("t")
			if err != nil {
				return
			}
			defer s.Close()
			for j := 0; j < 5; j++ {
				select {
				case <-s.C:
				case <-s.Done():
					return
				case <-time.After(time.Millisecond):
				}
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				h.Publish("t", Message{Event: EventGTDChanged})
			}
		}()
	}
	wg.Wait()
}
