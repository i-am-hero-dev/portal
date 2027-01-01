package runnercli

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
)

// A run cancelled while a chunk is on its way keeps the chunks behind it and the screen.
func TestLogShipper_ACancelKeepsWhatWasNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		hub.slow["log"] = time.Second
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		s := &LogShipper{Send: c, RunID: "run1", Mask: NewMasker(), Log: zap.NewNop(), Every: 10 * time.Second}
		stop := s.Start(ctx)
		s.Write(strings.Repeat("a line of the run\n", 10_000) + "the last line\n")
		s.Snapshot("the last screen")
		time.Sleep(10*time.Second + 500*time.Millisecond) // the first chunk is on its way
		cancel()
		synctest.Wait()
		stop()
		var sent strings.Builder
		for _, call := range hub.all() {
			sent.WriteString(call.body)
		}
		assert.Greater(t, len(hub.all()), 2)
		assert.Contains(t, sent.String(), "the last line")
		assert.Contains(t, sent.String(), "the last screen")
	})
}

// The last lines of a run arrive once after a long limit: when the run stops at once, and
// when it is cancelled while a send waits.
func TestLogShipper_TheLastLinesOutlastAPause(t *testing.T) {
	for name, cancelled := range map[string]bool{"stopped at once": false, "cancelled while a send waits": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, hub := timedClient(t)
				hub.refuse["lease"] = "29"
				requireRefused(t, send(c, "/api/runner/v1/lease"))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				s := &LogShipper{Send: c, RunID: "run1", Mask: NewMasker(), Log: zap.NewNop(), Every: 10 * time.Second}
				stop := s.Start(ctx)
				s.Write("the last line\n")
				if cancelled {
					time.Sleep(15 * time.Second) // the tick waits for the limit
					cancel()
					synctest.Wait()
				}
				stop()
				taken := hub.taken("log")
				assert.Len(t, taken, 1)
				for _, at := range taken {
					assert.GreaterOrEqual(t, at, 29*time.Second)
				}
			})
		})
	}
}

// A hub that is slow to take a chunk still gets it, from a tick and from the last flush.
func TestLogShipper_ASlowUploadIsNotCutShort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		hub.slow["log"] = 12 * time.Second
		s := &LogShipper{Send: c, RunID: "run1", Mask: NewMasker(), Log: zap.NewNop(), Every: 10 * time.Second}
		stop := s.Start(t.Context())
		s.Write("the first line\n")
		time.Sleep(10*time.Second + 500*time.Millisecond) // the tick's chunk is on its way
		s.Write("the last line\n")
		stop()
		var sent []string
		for _, call := range hub.all() {
			sent = append(sent, call.body)
		}
		assert.Equal(t, []string{"the first line\n", "the last line\n"}, sent)
		assert.Zero(t, hub.cut, "no upload was given up")
	})
}
