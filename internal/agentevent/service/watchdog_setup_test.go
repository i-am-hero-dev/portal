package service

import (
	"time"

	"go.uber.org/zap"
)

func newTestWatchdog(t interface{ Fatalf(string, ...any) }, st *fakeStalls, push *recordingPush, now *time.Time) *Watchdog {
	wd, err := NewWatchdog(WatchdogConfig{
		Stalls: st, Thresholds: fixedLimits(15 * time.Minute), Owners: fakeOwners{}, Push: push,
		Log: zap.NewNop(), Now: func() time.Time { return *now },
	})
	if err != nil {
		t.Fatalf("new watchdog: %v", err)
	}
	return wd
}
