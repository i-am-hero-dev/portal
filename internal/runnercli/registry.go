package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// Folder kinds.
const (
	KindWorktree = "worktree" // test and hands-on runs: a worktree of the checkout
	KindClone    = "clone"    // auto runs: a --shared clone the agent writes
)

// Folder is one run folder the runner made and owns (runs.json). Nothing
// is ever deleted that is not in here (HERO-157 "before every delete").
type Folder struct {
	Path    string `json:"path"`
	Repo    string `json:"repo"`
	TaskKey string `json:"taskKey"`
	Branch  string `json:"branch"`
	// Checkout is the owner's checkout it was made from.
	Checkout string `json:"checkout"`
	// Kind is "worktree" (hands-on and test runs) or "clone" (auto, HERO-158).
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
	LastUsed  time.Time `json:"lastUsed"`
	// LiveRun is the id of the run using it now ("" when idle).
	LiveRun string `json:"liveRun,omitempty"`
	// Fetched: the agent's branch of a clone was fetched into the checkout
	// after its last run, so the clone holds nothing the checkout lacks.
	Fetched bool `json:"fetched,omitempty"`
	// Uncommitted: the clone's working tree had changes git would lose
	// when it was last checked (after FetchOut), or commits beside its
	// branch; such a folder is dirty.
	Uncommitted bool `json:"uncommitted,omitempty"`
	// Finished: the hosted session in it ended well. Written before its
	// commits are delivered, so a restarted runner can go on with that.
	Finished bool `json:"finished,omitempty"`
	// Fresh counts the commits that session leaves to deliver, saved with
	// Finished: after the push they no longer look new.
	Fresh int `json:"fresh,omitempty"`
	// Undelivered says why commits of a hosted session did not leave this
	// machine; "" = they did, or there are none.
	Undelivered string `json:"undelivered,omitempty"`
	// MergedTip is the commit GitHub's copy of the branch was at when the run
	// started, if all of it is merged; the push may replace it.
	MergedTip string `json:"mergedTip,omitempty"`
	// Behind says why the default branch is not in the task's branch, for the
	// prompt of the run that has the folder (branch_main.go).
	Behind string `json:"behind,omitempty"`
	// Unserved: the agent works without the recipe of the repo (unserved.go).
	Unserved bool `json:"unserved,omitempty"`
}

// Registry is runs.json in the data dir. Runs, the daily sweep and the
// CLI (`iamhero rm`, another process) all write it: every read and
// write holds the in-process mutex and an flock on runs.json.lock, so two
// processes never interleave.
type Registry struct {
	path string
	// mu is shared by every Registry of the same file in this process.
	// flock alone does not keep two of them apart everywhere: on a folder
	// shared into a Docker Desktop VM, two opens of runs.json.lock in one
	// process both got the lock and one write was lost.
	mu *sync.Mutex
}

// registryLocks holds one mutex per registry file for the whole process.
var registryLocks sync.Map // path → *sync.Mutex

// NewRegistry opens the registry of dataDir.
func NewRegistry(dataDir string) *Registry {
	path := filepath.Join(dataDir, "runs.json")
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	mu, _ := registryLocks.LoadOrStore(path, &sync.Mutex{})
	return &Registry{path: path, mu: mu.(*sync.Mutex)} //nolint:forcetypeassert // the map holds only *sync.Mutex
}

func (r *Registry) load() ([]Folder, error) {
	raw, err := os.ReadFile(r.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", r.path, err)
	}
	var fs []Folder
	if err := json.Unmarshal(raw, &fs); err != nil {
		return nil, fmt.Errorf("parse %s: %w", r.path, err)
	}
	return fs, nil
}

// save writes atomically (temp file + rename): a crash never leaves a
// half-written registry, which would make every folder "unknown".
func (r *Registry) save(fs []Folder) error { return saveJSON(r.path, fs) }

// saveJSON writes v to path atomically: a temp file in the same folder, synced, renamed.
func saveJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", filepath.Base(path), err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	out, err := os.CreateTemp(filepath.Dir(path), ".tmp-*.json")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	tmp := out.Name()
	defer os.Remove(tmp) //nolint:errcheck // gone after the rename; cleans up a failed write
	if _, err := out.Write(raw); err != nil {
		_ = out.Close() //nolint:errcheck // the write error is the one to report
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := out.Sync(); err != nil {
		_ = out.Close() //nolint:errcheck // the sync error is the one to report
		return fmt.Errorf("sync %s: %w", path, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return os.Rename(tmp, path)
}

// lock takes the mutex and the file lock; the returned func releases both.
func (r *Registry) lock() (func(), error) {
	r.mu.Lock()
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		r.mu.Unlock()
		return nil, fmt.Errorf("registry dir: %w", err)
	}
	f, err := os.OpenFile(r.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		r.mu.Unlock()
		return nil, fmt.Errorf("registry lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close() //nolint:errcheck // the lock error is the one to report
		r.mu.Unlock()
		return nil, fmt.Errorf("registry lock: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) //nolint:errcheck // closing the file releases it anyway
		_ = f.Close()                                   //nolint:errcheck // read-only use
		r.mu.Unlock()
	}, nil
}

// List returns the folders.
func (r *Registry) List() ([]Folder, error) {
	unlock, err := r.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	return r.load()
}

// Find returns the folder at path.
func (r *Registry) Find(path string) (*Folder, error) {
	fs, err := r.List()
	if err != nil {
		return nil, err
	}
	for i := range fs {
		if fs[i].Path == path {
			return &fs[i], nil
		}
	}
	return nil, fmt.Errorf("%s is not a run folder of this runner (not in runs.json)", path)
}

// Update applies f to the folder list and saves it.
func (r *Registry) Update(f func([]Folder) []Folder) error {
	unlock, err := r.lock()
	if err != nil {
		return err
	}
	defer unlock()
	fs, err := r.load()
	if err != nil {
		return err
	}
	return r.save(f(fs))
}

// Put adds or replaces the folder with the same path.
func (r *Registry) Put(f *Folder) error {
	return r.Update(func(fs []Folder) []Folder {
		for i := range fs {
			if fs[i].Path == f.Path {
				fs[i] = *f
				return fs
			}
		}
		return append(fs, *f)
	})
}

// Drop removes the folder with path.
func (r *Registry) Drop(path string) error {
	return r.Update(func(fs []Folder) []Folder {
		out := fs[:0]
		for i := range fs {
			if fs[i].Path != path {
				out = append(out, fs[i])
			}
		}
		return out
	})
}

// removingMark is LiveRun while a folder is being removed: a run that
// wants it in the meantime sees it in use.
const removingMark = "removing"

// Reserve marks the folder at path as being removed, only if no run uses
// it now, in one locked update (HERO-168 review: a sweep must not delete a
// folder a run took after the sweep looked). It reports whether it did.
func (r *Registry) Reserve(path string) (bool, error) {
	ok := false
	err := r.Update(func(fs []Folder) []Folder {
		for i := range fs {
			if fs[i].Path == path && fs[i].LiveRun == "" {
				fs[i].LiveRun, ok = removingMark, true
			}
		}
		return fs
	})
	return ok, err
}

// Unreserve gives a reserved folder back (its removal failed).
func (r *Registry) Unreserve(path string) error {
	return r.Update(func(fs []Folder) []Folder {
		for i := range fs {
			if fs[i].Path == path && fs[i].LiveRun == removingMark {
				fs[i].LiveRun = ""
			}
		}
		return fs
	})
}
