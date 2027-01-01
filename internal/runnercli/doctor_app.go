package runnercli

import (
	"context"
	"fmt"
	"time"
)

type appAnswer struct {
	ok  bool
	why string
	at  time.Time
}

// app says whether the iamhero App can deliver to repo. verified false: the hub did not
// answer for this pass, and reason says what it answered before.
func (d *Doctor) app(ctx context.Context, repo string) (ok bool, reason string, verified bool) {
	if d.AppAccess == nil {
		return false, "not asked", true
	}
	d.mu.Lock()
	if a, ok := d.appCache[repo]; ok && time.Since(a.at) < time.Hour {
		d.mu.Unlock()
		return a.ok, a.why, true
	}
	d.mu.Unlock()
	res, err := d.AppAccess(ctx, repo)
	if _, limited := rateLimited(err); limited {
		// No answer about the repo: not kept and no older one made newer, so the next pass asks again.
		d.mu.Lock()
		defer d.mu.Unlock()
		why := "not verified, the hub refused the check for its rate limit"
		if old, ok := d.appCache[repo]; ok {
			was := "no access"
			if old.ok {
				was = "access"
			}
			why += fmt.Sprintf(" (%s %d min ago)", was, int(time.Since(old.at).Minutes()))
		}
		return false, why, false
	}
	a := appAnswer{at: time.Now()}
	switch {
	case err != nil:
		a.why = err.Error()
	default:
		a.ok, a.why = res.App, res.Reason
	}
	d.mu.Lock()
	if d.appCache == nil {
		d.appCache = map[string]appAnswer{}
	}
	d.appCache[repo] = a
	d.mu.Unlock()
	return a.ok, a.why, true
}
