package views

import (
	"cmp"
	"strings"
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// wall is a length of time in at most two units.
func wall(d time.Duration) string {
	m := int(d.Minutes())
	switch {
	case m < 1:
		return "<1m"
	case m < 60:
		return itoa(m) + "m"
	case m < 24*60:
		return itoa(m/60) + "h " + itoa(m%60) + "m"
	}
	return itoa(m/(24*60)) + "d " + itoa(m/60%24) + "h"
}

func stripLabel(busy int) string {
	return "worked in " + itoa(busy) + " of the last " + itoa(model.ActivitySlots) + " five-minute slots"
}

func roleText(r model.Role) string {
	return cmp.Or(map[model.Role]string{model.RoleTasks: "gives it tasks", model.RoleReviews: "only reviews"}[r], "does not use it")
}

// rolesText is what the orchestrator of each project uses the session for.
func rolesText(roles []model.ProjectRole) string {
	if len(roles) == 0 {
		return roleText(model.RoleNone)
	}
	out := make([]string, len(roles))
	for i := range roles {
		out[i] = roles[i].Key + ": " + roleText(roles[i].Role)
	}
	return strings.Join(out, " · ")
}

// whereText is where the session runs, as its hook said.
func whereText(r *AllSessionRow) string {
	where := cmp.Or(r.Machine, "a computer that is not known")
	p := r.Process
	if p == nil {
		return where
	}
	for _, part := range []string{p.App, p.TTY} {
		if part != "" {
			where += " · " + part
		}
	}
	where += " · process " + itoa(p.PID)
	if p.Herdr != "" {
		where += " · Herdr terminal " + p.Herdr
	}
	return where
}
