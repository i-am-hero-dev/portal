package model

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxChanges bounds how many changes of the settings are kept.
const MaxChanges = 50

// Change is one change of the settings, for the log on the card.
type Change struct {
	At time.Time `bson:"at"`
	// By names the key and the machine and session it was used from, "" for a
	// person on the site. ByID is the id of the key or the person.
	By   string `bson:"by,omitempty"`
	ByID string `bson:"byID,omitempty"`
	// Session is the session the caller named itself as.
	Session string `bson:"session,omitempty"`
	// What says each setting with its old and new value.
	What []string `bson:"what"`
}

// What a session is for.
const (
	UseTasks   = "tasks"
	UseReviews = "reviews"
)

// Use is what the session is for, "" when the orchestrator does not use it.
func (s *Settings) Use(id string) string {
	switch {
	case slices.Contains(s.Reviewers, id):
		return UseReviews
	case slices.Contains(s.Sessions, id):
		return UseTasks
	}
	return ""
}

// Diff says in words what is different in next, nil when nothing is.
func (s *Settings) Diff(next *Settings) []string {
	var out []string
	add := func(differs bool, text string) {
		if differs {
			out = append(out, text)
		}
	}
	add(s.On != next.On, map[bool]string{true: "turned on", false: "turned off"}[next.On])
	add(s.Paused != next.Paused, map[bool]string{true: "paused", false: "resumed"}[next.Paused])
	add(s.Goal != next.Goal, "goal "+orNone(s.Goal)+" → "+orNone(next.Goal))
	add(s.HandOut != next.HandOut, "tasks that nobody has, handed out: "+handOutName(s.HandOut)+" → "+handOutName(next.HandOut))
	add(s.Executors != next.Executors, fmt.Sprintf("live executors %d → %d", s.Executors, next.Executors))
	add(s.Heartbeat != next.Heartbeat, fmt.Sprintf("heartbeat %d → %d minutes", s.Heartbeat, next.Heartbeat))
	add(s.DailyUSD != next.DailyUSD, "daily limit "+usd(s.DailyUSD)+" → "+usd(next.DailyUSD)+" USD")
	add(reviewLimit(s.ReviewUSD) != reviewLimit(next.ReviewUSD), "daily limit of reviews "+reviewLimit(s.ReviewUSD)+" → "+reviewLimit(next.ReviewUSD))
	seen := map[string]bool{}
	for _, id := range slices.Concat(s.Sessions, s.Reviewers, next.Sessions, next.Reviewers) {
		if !seen[id] {
			seen[id] = true
			add(s.Use(id) != next.Use(id), "session "+ShortSession(id)+": "+useName(s.Use(id))+" → "+useName(next.Use(id)))
		}
	}
	return out
}

// ShortSession is the start of a session id that people know it by: the program,
// when the id names one, and 8 characters.
func ShortSession(id string) string {
	program := ""
	for _, p := range []string{"codex-", "pi-"} {
		if strings.HasPrefix(id, p) {
			program, id = p, id[len(p):]
		}
	}
	return program + id[:min(8, len(id))]
}

func handOutName(v string) string {
	switch v {
	case HandOutGoal:
		return "the goal and its subtasks"
	case HandOutOff:
		return "none"
	}
	return "the whole project"
}

func useName(use string) string {
	if use == "" {
		return "not used"
	}
	return use
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func reviewLimit(v *float64) string {
	if v == nil {
		return "none of its own"
	}
	return usd(*v) + " USD"
}

func usd(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
