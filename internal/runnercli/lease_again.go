package runnercli

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// leasePause is the wait after a request for work that failed.
const leasePause = 5 * time.Second

// leaseAgain are the waits after the first requests in a row whose connection was lost.
// The first request after a sleep of the machine always finds the old connection gone,
// and the machine may be awake for only some seconds. After them it is leasePause.
var leaseAgain = []time.Duration{300 * time.Millisecond, 1500 * time.Millisecond}

// leaseWait is how long to wait after the lost-th lost connection in a row, 0 for
// another failure.
func leaseWait(lost int) time.Duration {
	if lost < 1 || lost > len(leaseAgain) {
		return leasePause
	}
	return leaseAgain[lost-1]
}

// leaseFailed logs a failed request for work and waits. It returns the number of lost
// connections in a row.
func (l *Loop) leaseFailed(ctx context.Context, lost int, err error) int {
	if lost++; !connectionLost(err) {
		lost = 0
	}
	wait := leaseWait(lost)
	l.Log.Warn("lease failed: no run can come until the next try", zap.Error(err), zap.Int("lostInARow", lost), zap.Duration("nextTry", wait))
	sleepCtx(ctx, wait)
	return lost
}

// clocks are the time of day and a time that stands still while the machine sleeps.
type clocks func() (wall time.Time, awake time.Duration)

func systemClocks() clocks {
	awake := utc.Stopwatch()
	return func() (time.Time, time.Duration) { return utc.Now().Round(0), awake() }
}

// sleptLong is a difference of the clocks that is no correction of the time of day.
const sleptLong = 10 * time.Second

// sleepLog tells of the times in which the machine slept: no timer and no request ran in
// them, so a run that was queued meanwhile was not taken, and nothing else says why.
type sleepLog struct {
	now   clocks
	log   *zap.Logger
	wall  time.Time
	awake time.Duration
}

func newSleepLog(now clocks, log *zap.Logger) *sleepLog {
	if now == nil {
		now = systemClocks()
	}
	s := &sleepLog{now: now, log: log}
	s.wall, s.awake = now()
	return s
}

// look compares the clocks with those of the look before.
func (s *sleepLog) look() {
	wall, awake := s.now()
	if slept := wall.Sub(s.wall) - (awake - s.awake); slept > sleptLong {
		s.log.Warn("the machine was asleep: it asked for no work in that time", zap.Duration("slept", slept.Round(time.Second)), zap.Time("notBefore", s.wall), zap.Time("until", wall))
	}
	s.wall, s.awake = wall, awake
}
