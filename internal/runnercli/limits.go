package runnercli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"iamhero.dev/internal/claudelimits"
)

// How often a profile's cached usage file is read again, and the biggest file
// that is read at all. The cache only changes when Claude Code fetches the
// usage (minutes apart), so reading it on every hello beat would be waste; and
// .claude.json holds a lot besides the usage, so a runaway file is skipped.
const (
	limitsReadEvery = time.Minute
	maxClaudeJSON   = 64 << 20
)

// usageWindow is one window of Claude Code's cached usage: a percent 0..100
// and an ISO reset time. utilization_precise is the same number with decimals.
type usageWindow struct {
	Utilization        *float64 `json:"utilization"`
	UtilizationPrecise *float64 `json:"utilization_precise"`
	ResetsAt           string   `json:"resets_at"`
}

// claudeJSONUsage is the part of a profile's .claude.json this reads. The
// account is only checked for being there (to tell "not signed in" from "not
// measured yet"): it is never copied anywhere.
type claudeJSONUsage struct {
	OAuthAccount json.RawMessage `json:"oauthAccount"`
	Cached       *struct {
		FetchedAtMs int64 `json:"fetchedAtMs"`
		Utilization struct {
			FiveHour *usageWindow `json:"five_hour"`
			SevenDay *usageWindow `json:"seven_day"`
		} `json:"utilization"`
	} `json:"cachedUsageUtilization"`
}

// ReadCachedLimits reads the usage Claude Code cached for the profile whose
// config folder is dir. It costs nothing: no model call, no network, no token.
// A window the cache does not have is unknown, never 0. Default folders keep the
// file next to the folder (~/.claude.json for ~/.claude), so both places are
// read and the one that says the most wins: Claude Code also leaves a small
// file without account or cache inside ~/.claude whenever something runs with
// CLAUDE_CONFIG_DIR=~/.claude, and that file must not hide the real login.
func ReadCachedLimits(dir, home string) *claudelimits.Limits {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return &claudelimits.Limits{Reason: claudelimits.ReasonNoFolder}
	}
	candidates := []string{filepath.Join(dir, ".claude.json")}
	if home != "" && filepath.Clean(dir) == filepath.Join(home, ".claude") {
		candidates = append(candidates, filepath.Join(home, ".claude.json"))
	}
	var best *claudelimits.Limits
	for _, p := range candidates {
		l, err := readUsageFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			l = &claudelimits.Limits{Reason: claudelimits.ReasonUnavailable}
		}
		if best == nil || limitsRank(l) > limitsRank(best) {
			best = l
		}
	}
	if best == nil {
		return &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}
	}
	return best
}

// limitsRank orders what a candidate file told us: numbers beat "signed in,
// nothing measured", which beats "not signed in" (a stub), which beats a file
// that could not be read. The first file wins a tie.
func limitsRank(l *claudelimits.Limits) int {
	switch {
	case l.Weekly.Known() || l.FiveHour.Known():
		return 3
	case l.Reason == claudelimits.ReasonNotMeasured:
		return 2
	case l.Reason == claudelimits.ReasonNotSignedIn:
		return 1
	default:
		return 0
	}
}

func readUsageFile(path string) (*claudelimits.Limits, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller tells "no such file" from the rest
	}
	if !st.Mode().IsRegular() || st.Size() > maxClaudeJSON {
		return nil, errors.New("not a readable .claude.json")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err //nolint:wrapcheck // see above
	}
	var f claudeJSONUsage
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err //nolint:wrapcheck // any read problem is "source unavailable"
	}
	signedIn := len(f.OAuthAccount) > 0 && string(f.OAuthAccount) != "null"
	if f.Cached == nil {
		if !signedIn {
			return &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}, nil
		}
		return &claudelimits.Limits{Reason: claudelimits.ReasonNotMeasured}, nil
	}
	at := time.UnixMilli(f.Cached.FetchedAtMs).UTC()
	l := &claudelimits.Limits{
		Weekly:   cachedWindow(f.Cached.Utilization.SevenDay, at),
		FiveHour: cachedWindow(f.Cached.Utilization.FiveHour, at),
		Source:   claudelimits.SourceCache,
	}
	if !l.Weekly.Known() && !l.FiveHour.Known() {
		l.Reason = claudelimits.ReasonNotMeasured
	}
	return l, nil
}

// cachedWindow turns one cached window into a Window measured at `at` (when
// Claude Code fetched it, not when this runner read the file); a missing
// window or number is unknown.
func cachedWindow(w *usageWindow, at time.Time) claudelimits.Window {
	if w == nil {
		return claudelimits.Window{}
	}
	used := w.UtilizationPrecise
	if used == nil {
		used = w.Utilization
	}
	if used == nil {
		return claudelimits.Window{}
	}
	out := claudelimits.Window{Used: used, At: at}
	if t, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil {
		t = t.UTC()
		out.ResetsAt = &t
	}
	return out
}

// LimitsReader reads each profile's cached usage file at most once a minute.
// The cache only changes when Claude Code fetches the usage (minutes apart),
// so reading it on every hello would be waste. The rate-limit events of runs
// are not used: a run the runner starts goes through the model endpoint's key
// in its own throwaway config folder, so its limits are not any profile's.
type LimitsReader struct {
	mu    sync.Mutex
	now   func() time.Time
	files map[string]fileRead
}

type fileRead struct {
	at time.Time
	l  *claudelimits.Limits
}

// NewLimitsReader creates a reader with the real clock.
func NewLimitsReader() *LimitsReader {
	return &LimitsReader{now: func() time.Time { return time.Now().UTC() }, files: map[string]fileRead{}}
}

// For is the limits to report for the profile whose folder is dir.
func (r *LimitsReader) For(dir, home string) *claudelimits.Limits {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	fr, ok := r.files[dir]
	if !ok || now.Sub(fr.at) >= limitsReadEvery {
		fr = fileRead{at: now, l: ReadCachedLimits(dir, home)}
		r.files[dir] = fr
	}
	return fr.l
}
