package usagelimit

import "time"

const (
	// cushion: the first request right at the reset is often still refused.
	cushion = 30 * time.Second
	// MaxWait is the longest wait for a named reset: a week and a day. A later one
	// is misread.
	MaxWait = 8 * 24 * time.Hour
	// maxBlind is how long a session waits in all when no reset is named.
	maxBlind = 24 * time.Hour
	// maxStops bounds the stops in a row, whatever they name.
	maxStops = 60
)

// Waits counts the stops of one session that came one after another, with no
// finished turn between them. The zero value is ready. It can be saved as JSON.
type Waits struct {
	Stops int `json:"stops"`
	// BlindSince is the first stop in a row that named no reset.
	BlindSince time.Time `json:"blindSince,omitzero"`
}

// Next is until when to wait after stop, false when waiting makes no sense any
// more and the turn counts as failed.
func (w *Waits) Next(stop *Stop, now time.Time) (time.Time, bool) {
	w.Stops++
	if w.Stops > maxStops {
		return time.Time{}, false
	}
	if at := stop.ResetAt; !at.IsZero() {
		w.BlindSince = time.Time{}
		if at.Sub(now) > MaxWait {
			return time.Time{}, false
		}
		// A reset that has just passed did not open the limit yet.
		return later(at, now.Add(time.Minute)).Add(cushion).UTC(), true
	}
	if w.BlindSince.IsZero() {
		w.BlindSince = now
	}
	waited := now.Sub(w.BlindSince)
	if waited >= maxBlind {
		return time.Time{}, false
	}
	// 15 minutes at first, up to an hour: a five-hour window opens unannounced.
	return now.Add(min(max(waited, 15*time.Minute), time.Hour)).UTC(), true
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
