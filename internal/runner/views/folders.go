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

// profileVals is the hx-vals of a Make default button, built with json.Marshal
// so a runner-reported name never lands in markup unescaped.
func profileVals(name string) string {
	b, err := json.Marshal(map[string]string{"profile": name})
	if err != nil {
		return "{}"
	}
	return string(b)
}

// defaultPending says that a default-login change waits for the runner and for
// how long; an offline runner takes it when it connects.
func defaultPending(r *model.Runner, now time.Time) string {
	s := "default login change to " + r.SetDefault + " requested"
	if !r.SetDefaultAt.IsZero() {
		s += " " + agoWords(now.Sub(r.SetDefaultAt))
	}
	if !r.Online(now) {
		return s + "; the runner is offline, it applies when it connects"
	}
	return s + ", waiting for the runner's answer (it applies at its next hello)"
}

// agoWords is ageWords with "just now" for under a minute: "0m ago" reads as
// a bug right after a press.
func agoWords(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	return ageWords(d)
}

// defaultResultLine says how the runner answered the last default-login
// request: changed, or refused with its reason. The text is machine-written;
// templ escapes it.
func defaultResultLine(r *model.Runner, now time.Time) string {
	res := r.DefaultResult
	when := ""
	if !res.At.IsZero() {
		when = ", " + agoWords(now.Sub(res.At))
	}
	if res.Applied {
		return "default login changed to " + res.Profile + when
	}
	reason := res.Reason
	if reason == "" {
		reason = "no reason given"
	}
	return "default login not changed to " + res.Profile + ": the runner refused it (" + reason + ")" + when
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
		if r.SetDefault != "" && now.Sub(r.SetDefaultAt) < time.Minute {
			return true // a default-login request still waits for the runner's answer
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
