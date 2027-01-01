package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	cacheBuilds = "builds"  // the folder in GoCacheDir with the numbered caches
	cacheMaking = ".making" // ends the name of one that is being filled
	cacheGone   = ".gone"   // ends the name of one that is being removed
)

var (
	cacheNumber = regexp.MustCompile(`^[1-9][0-9]*$`)
	// cacheHalf is a folder that is being filled or removed; 0 stands for WasPath.
	cacheHalf = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(making|gone)$`)
)

// cacheFolder is a folder that GOCACHE pointed at from Since to Until, zero = still does.
type cacheFolder struct {
	Path  string    `json:"path"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	// Emptied is when an empty cache took its place, zero = it did not.
	Emptied time.Time `json:"emptied"`
}

// cacheState is what the runner has to know after a restart. It is stored before GOCACHE
// moves. Which folder is current is not in it: the setting itself says that.
type cacheState struct {
	// Dir is GoCacheDir, also after it was taken out of the config.
	Dir string `json:"dir"`
	// Was is the owner's own GOCACHE of `go env -w`, "" = there was none; WasPath is the
	// folder that go commands used then.
	Was     string        `json:"was"`
	WasPath string        `json:"wasPath"`
	Last    int           `json:"last"` // the highest number given so far
	Folders []cacheFolder `json:"folders"`
}

func (s *cacheState) builds() string { return filepath.Join(s.Dir, cacheBuilds) }

// numbered: the path is one of the runner's own folders.
func (s *cacheState) numbered(path string) bool {
	return filepath.Dir(path) == s.builds() && cacheNumber.MatchString(filepath.Base(path))
}

func (s *cacheState) folder(path string) *cacheFolder {
	i := slices.IndexFunc(s.Folders, func(f cacheFolder) bool { return f.Path == path })
	if i < 0 {
		return nil
	}
	return &s.Folders[i]
}

// wasFile is a second copy of the state in GoCacheDir/builds, for its old value: the
// owner's setting has to come back also when the runner's data folder got lost.
const wasFile = "old-gocache.json"

// loadCacheState returns nil when there is no state. One that cannot be understood is put
// aside: it would stop the upkeep for good.
func loadCacheState(file string) (*cacheState, error) {
	raw, err := os.ReadFile(file) //nolint:gosec // the runner's own file
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // no state is an answer, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("read the state of the Go build cache: %w", err)
	}
	var s cacheState
	if err = json.Unmarshal(raw, &s); err != nil {
		if err = os.Rename(file, file+".bad"); err != nil {
			return nil, fmt.Errorf("a damaged state of the Go build cache: %w", err)
		}
		return nil, nil //nolint:nilnil // the same as none
	}
	return &s, nil
}

func (s *cacheState) save(file string) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0o700); err == nil {
		err = os.WriteFile(file+".new", append(raw, '\n'), 0o600)
	}
	if err == nil {
		err = os.Rename(file+".new", file)
	}
	if err != nil {
		return fmt.Errorf("store the state of the Go build cache: %w", err)
	}
	return nil
}

// runnerFolder returns the GoCacheDir of a path that looks like a numbered folder.
func runnerFolder(path string) (dir string, ok bool) {
	builds := filepath.Dir(path)
	return filepath.Dir(builds), filepath.Base(builds) == cacheBuilds && cacheNumber.MatchString(filepath.Base(path))
}

// beginCacheState is the state when there was none, or it got lost; nil: there is nothing
// to do. dir is the GoCacheDir of now, "" = none. A setting that points at a numbered folder
// is the runner's when the copy beside that says so, also in another GoCacheDir.
func beginCacheState(dir string, env goEnv) (*cacheState, error) {
	if of, ok := runnerFolder(env.cache); ok {
		before, err := loadCacheState(filepath.Join(of, cacheBuilds, wasFile))
		if err != nil {
			return nil, err
		}
		if before != nil {
			// settle closes the folder
			return &cacheState{Dir: of, Was: before.Was, WasPath: before.WasPath, Folders: []cacheFolder{{Path: before.WasPath}}}, nil
		}
		if of == dir {
			return &cacheState{Dir: dir}, nil
		}
	}
	if dir == "" {
		return nil, nil //nolint:nilnil // said above
	}
	return &cacheState{Dir: dir, Was: env.set, WasPath: env.cache}, nil
}

// settle brings the folders up to date with the setting and the disk: every folder but
// current is one that GOCACHE pointed at until now at the latest. lost: there was no state,
// so nothing is known about the folders on the disk.
func (s *cacheState) settle(current string, lost bool, now time.Time) error {
	names, err := os.ReadDir(s.builds())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the folders of the Go build cache: %w", err)
	}
	for _, d := range names {
		path := filepath.Join(s.builds(), d.Name())
		if !s.numbered(path) {
			continue
		}
		if n, aerr := strconv.Atoi(d.Name()); aerr == nil {
			s.Last = max(s.Last, n)
		}
		if s.folder(path) == nil {
			// Gone before, and made again by a build that was given its path: no other uses it.
			until := time.Unix(1, 0).UTC()
			if lost {
				until = now
			}
			s.Folders = append(s.Folders, cacheFolder{Path: path, Until: until})
		}
	}
	if s.folder(current) == nil {
		s.Folders = append(s.Folders, cacheFolder{Path: current})
	}
	for i := range s.Folders {
		if f := &s.Folders[i]; f.Path == current {
			f.Until, f.Emptied = time.Time{}, time.Time{}
		} else if f.Until.IsZero() {
			f.Until = now
		}
	}
	return nil
}

// insideDir: path is a real folder below dir, not reached over a link.
func insideDir(dir, path string) bool {
	rel, err := filepath.Rel(realPath(dir), realPath(path))
	info, serr := os.Lstat(path)
	return err == nil && serr == nil && info.IsDir() && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
