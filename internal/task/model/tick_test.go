package model

import (
	"sync/atomic"
	"time"
)

var ticks atomic.Int64

// tick is a later time at every call: comments of a test come one after the other.
func tick() time.Time { return time.Unix(1_790_000_000+ticks.Add(1), 0).UTC() }
