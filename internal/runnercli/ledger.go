package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Resource is one thing that agent work made on this machine and that a cleaner may
// remove a while after its last use: a temp folder, a worktree, a Docker object, a Go
// cache. The ledger is the only list a cleaner removes from: nothing it does not hold is
// ever deleted, and nothing is deleted while it has a holder.
type Resource struct {
	// ID is the stable identity: the kind and the exact key ("tempdir:/private/tmp/x",
	// "container:3f2a…"). A name that only looks alike is another resource.
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Key is the absolute clean path, or the Docker id.
	Key string `json:"key"`
	// Creator is who made it: a run id, a session, a script. "" = not known, and a
	// resource whose owner is not known is never removed, only reported.
	Creator string `json:"creator,omitempty"`
	// Holders use it now: run ids, session ids, process ids as "pid:123". A holder id names
	// one use and is never reused after its release, so a late release or a Reconcile that
	// found it gone can never drop a newer use.
	Holders   []string  `json:"holders,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// LastUsed is when the last holder let it go; its idle time starts there.
	LastUsed time.Time `json:"lastUsed"`
	// Reservation: a cleaner is removing it. Nobody may take it meanwhile.
	Reservation *Reservation `json:"reservation,omitempty"`
	// Blocked says why it is kept whatever its age: a failed or interrupted removal. Only a
	// person clears it ("" = nothing blocks it); a cleaner never tries such an entry again.
	Blocked string `json:"blocked,omitempty"`
	// Unsure are the holders that the last Reconcile could not tell alive or gone. A release
	// takes its holder out; kept apart from Blocked, which only a person clears.
	Unsure []string `json:"unsureOf,omitempty"`
}

// Reservation is one cleaner's claim to remove a resource.
type Reservation struct {
	// Token is unique per reservation: only the cleaner that holds it may record the
	// removal or give it back.
	Token string `json:"token"`
	// By is the cleaner, as a holder id ("pid:123"): Reconcile asks whether it is alive,
	// so that a cleaner killed between the removal and Removed does not hold it forever.
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// ResourceID is the identity of a resource of kind at key.
func ResourceID(kind, key string) string { return kind + ":" + key }

// Errors a caller tells apart.
var (
	// ErrReserved: a cleaner is removing the resource; it cannot be handed out.
	ErrReserved = errors.New("the resource is being removed")
	// ErrNotInLedger: nothing is registered under the id; Register it.
	ErrNotInLedger = errors.New("the resource is not in the ledger")
	// ErrNotReserved: the reservation is not (or no longer) the caller's.
	ErrNotReserved = errors.New("the resource is not reserved by this cleaner")
	// ErrPlaceTaken: another entry has the place, under another kind or spelling. Use that one.
	ErrPlaceTaken = errors.New("another resource of the ledger has this place")
)

// Ledger is resources.json in the data dir. The runner and the CLI both write it: every
// read and write holds the in-process mutex and an flock on resources.json.lock, as the
// run folder registry does, so a check and its write are one step for every cleaner.
type Ledger struct {
	file Registry // only its path and its locks: the same locking as runs.json
	now  func() time.Time
}

// ledgerLocks holds one mutex per ledger file for the whole process.
var ledgerLocks sync.Map // path → *sync.Mutex

// NewLedger opens the ledger of dataDir. now is the clock (utc.Now in production).
func NewLedger(dataDir string, now func() time.Time) *Ledger {
	path := filepath.Join(dataDir, "resources.json")
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	mu, _ := ledgerLocks.LoadOrStore(path, &sync.Mutex{})
	return &Ledger{file: Registry{path: path, mu: mu.(*sync.Mutex)}, now: now} //nolint:forcetypeassert // the map holds only *sync.Mutex
}

func (l *Ledger) load() ([]Resource, error) {
	raw, err := os.ReadFile(l.file.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", l.file.path, err)
	}
	var rs []Resource
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, fmt.Errorf("parse %s: %w", l.file.path, err)
	}
	return rs, nil
}

// update applies f under the locks and saves when f says it changed something.
func (l *Ledger) update(f func(rs []Resource) ([]Resource, bool)) error {
	unlock, err := l.file.lock()
	if err != nil {
		return err
	}
	defer unlock()
	rs, err := l.load()
	if err != nil {
		return err
	}
	out, changed := f(rs)
	if !changed {
		return nil
	}
	return saveJSON(l.file.path, out)
}

// List returns every resource.
func (l *Ledger) List() ([]Resource, error) {
	unlock, err := l.file.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return l.load()
}

// Register records a resource that creator made and holder uses now; both are required, so
// that nothing is idle or ownerless from the start. A path key must
// be absolute and clean; links in the folders above it are resolved, so one folder never
// has two entries. Registering an entry that is there adds the holder and starts its use
// anew. ErrReserved: it, something in it or something around it is being removed.
// ErrPlaceTaken names the entry that has this place already. The creator of an entry is
// never changed. The id it returns is the one to acquire and release: the key may be
// stored under another spelling than the given one.
func (l *Ledger) Register(kind, key, creator, holder string) (string, error) {
	if creator == "" || holder == "" {
		return "", fmt.Errorf("register %s %s: creator and holder are required", kind, key)
	}
	key, err := canonicalKey(key)
	if err != nil {
		return "", err
	}
	if err := storable(kind, key, creator, holder); err != nil { // the key once its links are resolved
		return "", err
	}
	id := ResourceID(kind, key)
	var refused error
	err = l.update(func(rs []Resource) ([]Resource, bool) {
		now := l.now()
		if reservedOver(rs, id, key) {
			refused = ErrReserved
			return rs, false
		}
		if other := sharing(rs, id, key); other != "" {
			refused = fmt.Errorf("%s: %w: %s", id, ErrPlaceTaken, other)
			return rs, false
		}
		if i := find(rs, id); i >= 0 {
			rs[i].Holders, rs[i].LastUsed = with(rs[i].Holders, holder), now
			return rs, true
		}
		r := Resource{ID: id, Kind: kind, Key: key, Creator: creator, CreatedAt: now, LastUsed: now}
		r.Holders = with(nil, holder)
		return append(rs, r), true
	})
	if err = errors.Join(err, refused); err != nil {
		return "", err
	}
	return id, nil
}

// canonicalKey keeps a Docker id as it is and makes a path the one name of its folder.
func canonicalKey(key string) (string, error) {
	if !strings.HasPrefix(key, "/") {
		if key == "" || strings.ContainsAny(key, "/.") {
			return "", fmt.Errorf("%q is neither an absolute path nor an id", key)
		}
		return key, nil
	}
	if filepath.Clean(key) != key || key == "/" {
		return "", fmt.Errorf("%q is not an absolute clean path", key)
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(key))
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", filepath.Dir(key), err)
	}
	key = filepath.Join(dir, filepath.Base(key))
	// A link would be a second boundary around its target, and could never be removed itself.
	if fi, err := os.Lstat(key); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a symlink: register what it points to", key)
	}
	return key, nil
}

// Acquire makes holder use the resource. ErrReserved: a cleaner is removing it, something in
// it or something around it.
func (l *Ledger) Acquire(id, holder string) error {
	if holder == "" {
		return fmt.Errorf("acquire %s: the holder is required", id)
	}
	if err := storable(holder); err != nil {
		return err
	}
	var refused error
	err := l.update(func(rs []Resource) ([]Resource, bool) {
		i := find(rs, id)
		if i < 0 {
			refused = fmt.Errorf("%s: %w", id, ErrNotInLedger)
			return rs, false
		}
		if reservedOver(rs, id, rs[i].Key) {
			refused = ErrReserved
			return rs, false
		}
		rs[i].Holders = with(rs[i].Holders, holder)
		return rs, true
	})
	return errors.Join(err, refused)
}

// Release lets holder go. When it was the last one, the idle time starts now: the time is
// read under the lock, so a release that waited for it is not dated back.
func (l *Ledger) Release(id, holder string) error {
	return l.update(func(rs []Resource) ([]Resource, bool) {
		now := l.now()
		i := find(rs, id)
		if i < 0 || !slices.Contains(rs[i].Holders, holder) {
			return rs, false
		}
		gone := func(h string) bool { return h == holder }
		rs[i].Holders = slices.DeleteFunc(rs[i].Holders, gone)
		rs[i].Unsure = slices.DeleteFunc(rs[i].Unsure, gone)
		if len(rs[i].Holders) == 0 {
			rs[i].LastUsed = now
		}
		return rs, true
	})
}
