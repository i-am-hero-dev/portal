package runnercli

import (
	"fmt"
	"sync"
)

// places keeps the number of sessions that work at once within the limit of the
// runner. A request for work can bring a run, so it has a place while it is open.
type places struct {
	// limit is Config.MaxRuns, 0 = none. others counts what works outside the pool.
	limit int
	// kept of the limit are for Codex sessions alone, see Config.CodexPlaces.
	kept int
	// others counts what works outside the pool: all of it, and the Codex sessions among it.
	others func() (all, codex int)

	mu      sync.Mutex
	leasing leaseKind
	// asking are the waiting sessions with a message and no place. The next free
	// one is theirs: a new run would else always be faster.
	asking map[*runSlot]bool
}

// leaseKind is what the open request for work may bring.
type leaseKind int

const (
	leaseNone leaseKind = iota
	leaseAny
	leaseCodex
)

// usage counts the places taken: all of them, and those of what is not a Codex session. Needs mu.
func (p *keeperPool) usage() (all, general int) {
	all = int(p.active.Load())
	codex := int(p.codex.Load())
	if p.places.others != nil {
		a, c := p.places.others()
		all, codex = all+a, codex+c
	}
	general = all - codex
	switch p.places.leasing {
	case leaseAny:
		return all + 1, general + 1
	case leaseCodex:
		return all + 1, general
	}
	return all, general
}

// countLocked changes how many sessions of the pool work. Needs mu, so usage sees both counts.
func (p *keeperPool) countLocked(codex bool, by int32) {
	p.active.Add(by)
	if codex {
		p.codex.Add(by)
	}
}

func (p *keeperPool) count(codex bool, by int32) {
	p.places.mu.Lock()
	defer p.places.mu.Unlock()
	p.countLocked(codex, by)
}

// claim takes a place for a session that waited, or notes that it asks for one.
func (p *keeperPool) claim(slot *runSlot) bool {
	p.places.mu.Lock()
	defer p.places.mu.Unlock()
	if !p.free(slot) {
		return false
	}
	p.countLocked(slot.codex, 1)
	return true
}

// free reports whether the slot may have a place, or notes that it asks for one. Needs mu.
func (p *keeperPool) free(slot *runSlot) bool {
	all, general := p.usage()
	full := all >= p.places.limit || (!slot.codex && general >= p.places.limit-p.places.kept)
	if p.places.limit > 0 && full {
		if p.places.asking == nil {
			p.places.asking = map[*runSlot]bool{}
		}
		p.places.asking[slot] = true
		return false
	}
	delete(p.places.asking, slot)
	return true
}

func (p *keeperPool) stopAsking(slot *runSlot) {
	p.places.mu.Lock()
	defer p.places.mu.Unlock()
	delete(p.places.asking, slot)
}

// startLease takes the place for the run that a request for work may bring. Not
// ok when none is free or waiting sessions ask for what is. codexOnly when only
// kept places are left for a new run.
func (p *keeperPool) startLease() (codexOnly, ok bool) {
	if p == nil {
		return false, true
	}
	p.places.mu.Lock()
	defer p.places.mu.Unlock()
	kind := leaseAny
	if p.places.limit > 0 {
		all, general := p.usage()
		askCodex, askGeneral := 0, 0
		for slot := range p.places.asking {
			if slot.codex {
				askCodex++
			} else {
				askGeneral++
			}
		}
		// A waiting session comes first, one that is not Codex only up to the places it may have.
		room := max(0, p.places.limit-p.places.kept-general)
		if p.places.limit-all-askCodex-min(askGeneral, room) <= 0 {
			return false, false
		}
		if room <= askGeneral {
			kind = leaseCodex
		}
	}
	p.places.leasing = kind
	return kind == leaseCodex, true
}

func (p *keeperPool) endLease() {
	if p == nil {
		return
	}
	p.places.mu.Lock()
	defer p.places.mu.Unlock()
	p.places.leasing = leaseNone
}

// working counts the runs that no hosted session follows, and the Codex sessions among them.
func (l *Loop) working() (all, codex int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active - l.parked, l.codex
}

// full says why the runner takes no work now, or "".
func (l *Loop) full() string {
	n, _ := l.working()
	if l.keepers != nil {
		n += int(l.keepers.active.Load())
	}
	if n >= l.Cfg.MaxRuns {
		return fmt.Sprintf("%d of %d runs going", n, l.Cfg.MaxRuns)
	}
	if fs, err := l.workspace().Reg.List(); err == nil && len(fs) >= l.Cfg.FolderLimit() {
		return fmt.Sprintf("%d run folders kept, limit %d: remove merged ones (iamhero folders)", len(fs), l.Cfg.FolderLimit())
	}
	if free, err := l.Doctor.FreeGB(l.Cfg.DataDir); err == nil && free < float64(l.Cfg.MinFreeGB) {
		return fmt.Sprintf("%.0f GB free, keeping %d GB", free, l.Cfg.MinFreeGB)
	}
	return l.lowMemory()
}

// park gives the place of a sandboxed run away while it waits for a usage limit.
// back asks for one again, false = none is free and the next one is its own; gone
// ends the asking.
func (l *Loop) park() (back func() bool, gone func()) {
	parked, slot := true, &runSlot{}
	count := func(by int) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.parked += by
	}
	count(1)
	gone = func() {
		if parked {
			parked = false
			count(-1)
		}
		if l.keepers != nil {
			l.keepers.stopAsking(slot)
		}
	}
	back = func() bool {
		if p := l.keepers; p != nil {
			p.places.mu.Lock()
			defer p.places.mu.Unlock()
			if !p.free(slot) {
				return false
			}
		}
		parked = false
		count(-1)
		return true
	}
	return back, gone
}
