package runnercli

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// Reserve marks the resource as being removed by cleaner by (a holder id such as "pid:123"),
// in one locked update, only when it may be removed now and has been idle for ttl. All of
// it is read again under the lock: a holder that came after the cleaner's scan wins, also
// one that took it and let it go again (its release moved LastUsed). What lies in the
// resource or around it counts too, see removable. It returns the token
// that Removed and Unreserve need, "" when it did not reserve.
func (l *Ledger) Reserve(id string, ttl time.Duration, by string) (string, error) {
	if by == "" {
		return "", fmt.Errorf("reserve %s: the cleaner is required", id)
	}
	if err := storable(by); err != nil {
		return "", err
	}
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("reservation token: %w", err)
	}
	token, ok := hex.EncodeToString(raw), false
	err := l.update(func(rs []Resource) ([]Resource, bool) {
		now := l.now()
		if i := find(rs, id); i >= 0 && removable(lookups{}, rs, i, ttl, now) == "" {
			rs[i].Reservation, ok = &Reservation{Token: token, By: by, At: now}, true
		}
		return rs, ok
	})
	if err != nil || !ok {
		return "", err
	}
	return token, nil
}

// Unreserve gives a reserved resource back after its removal failed, blocked with why so
// that it is reported and not tried again on its own. ErrNotReserved: token is not the
// reservation it has now.
func (l *Ledger) Unreserve(id, token, why string) error {
	return l.ended(id, token, func(rs []Resource, i int) []Resource {
		rs[i].Reservation, rs[i].Blocked = nil, "removal failed: "+why
		return rs
	})
}

// Removed drops a resource its cleaner reserved with token and removed. ErrNotReserved:
// the reservation is not that one any more (Reconcile gave it back meanwhile).
func (l *Ledger) Removed(id, token string) error {
	return l.ended(id, token, func(rs []Resource, i int) []Resource {
		return append(rs[:i], rs[i+1:]...)
	})
}

// ended applies f to the entry reserved with token, in one locked update.
func (l *Ledger) ended(id, token string, f func(rs []Resource, i int) []Resource) error {
	mine := false
	err := l.update(func(rs []Resource) ([]Resource, bool) {
		i := find(rs, id)
		if i < 0 || rs[i].Reservation == nil || rs[i].Reservation.Token != token {
			return rs, false
		}
		mine = true
		return f(rs, i), true
	})
	if err == nil && !mine {
		return fmt.Errorf("%s: %w", id, ErrNotReserved)
	}
	return err
}
