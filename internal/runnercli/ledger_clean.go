package runnercli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Liveness of a holder, as a cleaner can tell it.
type Liveness int

const (
	// HolderUnknown: nobody can tell (an unreachable hub, a process of another user).
	// It blocks removal: what cannot be told apart from live is kept.
	HolderUnknown Liveness = iota
	// HolderAlive still uses it.
	HolderAlive
	// HolderDead will never come back: its process exited, its run ended.
	HolderDead
)

// Reconcile asks alive about every holder and every reserving cleaner. It asks outside the
// locks (an answer may take a network call) and applies the answers in one locked update,
// to what is still there then; holder ids are never reused, so a holder found gone cannot
// be a newer use under the same id.
//   - A holder that is gone is dropped; when it was the last one the idle time starts now.
//   - A holder that cannot be told keeps the entry, listed in Unsure, until it can or lets go.
//   - A cleaner that is gone left its removal halfway: the reservation is given back and
//     the entry blocked for a person to look at, never removed again on its own.
func (l *Ledger) Reconcile(alive func(holder string) Liveness) error {
	rs, err := l.List()
	if err != nil {
		return err
	}
	told := map[string]Liveness{}
	for _, r := range rs {
		for _, h := range r.Holders {
			told[h] = alive(h)
		}
		if r.Reservation != nil {
			told[r.Reservation.By] = alive(r.Reservation.By)
		}
	}
	return l.update(func(rs []Resource) ([]Resource, bool) {
		now, changed := l.now(), false
		for i := range rs {
			changed = reconcileOne(&rs[i], told, now) || changed
		}
		return rs, changed
	})
}

// reconcileOne applies the answers to one entry and says whether it changed it. A holder
// or cleaner with no answer (it came after the look) counts as alive.
func reconcileOne(r *Resource, told map[string]Liveness, now time.Time) bool {
	answer := func(h string) Liveness {
		if v, ok := told[h]; ok {
			return v
		}
		return HolderAlive
	}
	changed := false
	if res := r.Reservation; res != nil && answer(res.By) == HolderDead {
		r.Reservation, r.Blocked, changed = nil, "removal stopped halfway: its cleaner "+res.By+" is gone", true
	}
	kept, unsure := []string{}, []string{}
	for _, h := range r.Holders {
		switch answer(h) {
		case HolderDead:
			changed = true
			continue
		case HolderUnknown:
			unsure = append(unsure, h)
		}
		kept = append(kept, h)
	}
	if len(kept) == 0 && len(r.Holders) > 0 {
		r.LastUsed = now
	}
	r.Holders = kept
	if !slices.Equal(r.Unsure, unsure) {
		r.Unsure, changed = unsure, true
	}
	return changed
}

// Due lists the resources a cleaner may try to remove: no holder, idle for at least ttl,
// not reserved, nothing blocks them, their owner is known, nothing of the ledger lies in
// them and what lies around them is as free. The list is advice: the
// cleaner still calls Reserve for each, which reads the ledger anew.
func (l *Ledger) Due(ttl time.Duration) ([]Resource, error) {
	rs, err := l.List()
	if err != nil {
		return nil, err
	}
	now, at, out := l.now(), lookups{}, []Resource{}
	for i := range rs {
		if removable(at, rs, i, ttl, now) == "" {
			out = append(out, rs[i])
		}
	}
	return out, nil
}

// SafePath refuses a path a cleaner must not remove: one that is not absolute and clean,
// one outside root, root itself, a symlink, or one that is reached through a link: a key of
// the ledger has none, so a folder on the way was swapped and this is another resource. It
// is checked right before the removal. root itself may be a link.
func SafePath(path, root string) error {
	switch {
	case !filepath.IsAbs(path) || filepath.Clean(path) != path:
		return fmt.Errorf("%q is not an absolute clean path", path)
	case !filepath.IsAbs(root) || filepath.Clean(root) != root:
		return fmt.Errorf("root %q is not an absolute clean path", root)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", root, err)
	}
	if realRoot == path || !strings.HasPrefix(path, strings.TrimSuffix(realRoot, "/")+"/") {
		return fmt.Errorf("%s is not inside %s", path, realRoot)
	}
	if dir, derr := filepath.EvalSymlinks(filepath.Dir(path)); derr == nil {
		if dir != filepath.Dir(path) {
			return fmt.Errorf("%s is reached through a link, it is really in %s", path, dir)
		}
	} else if !errors.Is(derr, os.ErrNotExist) {
		return fmt.Errorf("resolve %s: %w", filepath.Dir(path), derr)
	}
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil // nothing to remove; the entry can go
	}
	if err != nil {
		return fmt.Errorf("look at %s: %w", path, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", path)
	}
	return nil
}
