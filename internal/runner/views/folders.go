package views

import (
	"encoding/json"
	"time"

	"iamhero.dev/internal/runner/model"
)

// removeVals is the hx-vals of a Remove button, built with json.Marshal so
// a runner-reported path never lands in markup unescaped.
func removeVals(path string, discard bool) string {
	b, err := json.Marshal(map[string]string{"path": path, "discard": boolStr(discard)})
	if err != nil {
		return "{}"
	}
	return string(b)
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return ""
}

// lastResult is the newest removal result for path, nil when none.
func lastResult(st *model.Status, path string) *model.RemoveResult {
	for i := len(st.Removals) - 1; i >= 0; i-- {
		if st.Removals[i].Path == path {
			return &st.Removals[i]
		}
	}
	return nil
}

// goneResults are results of folders no longer reported (removed), newest
// first, at most 3: the page says what went away.
func goneResults(st *model.Status) []model.RemoveResult {
	have := map[string]bool{}
	for _, f := range st.Folders {
		have[f.Path] = true
	}
	var out []model.RemoveResult
	for i := len(st.Removals) - 1; i >= 0 && len(out) < 3; i-- {
		if r := st.Removals[i]; r.Removed && !have[r.Path] {
			out = append(out, r)
		}
	}
	return out
}

// removing says whether any runner still has a request not handed over
// or the page asked within the last minute: the panel then refreshes
// itself until the runner answered.
//
// Also after the runner took the request: until a result newer than the
// request shows up, for at most a minute (the removal itself takes a few
// seconds, HERO-178 review).
func removing(rs []*model.Runner, now time.Time) bool {
	for _, r := range rs {
		if len(r.Remove) > 0 {
			return true
		}
		if r.RemoveAt == nil || now.Sub(*r.RemoveAt) > time.Minute {
			continue
		}
		answered := false
		for _, res := range r.Status.Removals {
			if !res.At.Before(*r.RemoveAt) {
				answered = true
			}
		}
		if !answered {
			return true
		}
	}
	return false
}

func folderChip(state string) string {
	switch state {
	case model.FolderLive:
		return "t-c-green"
	case model.FolderDirty:
		return "t-s-amber"
	}
	return "t-c-gray"
}
