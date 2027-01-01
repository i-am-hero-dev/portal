package views

import (
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// FeedRow is one hook event on the Agent tab. Tool and Summary are
// agent-written; templ escapes them and nothing here builds HTML.
type FeedRow struct {
	Clock   string // "14:19:05" (UTC)
	ISO     string // datetime attribute
	Ago     string // "2m"
	Tool    string
	Summary string
}

func feedRow(a model.Activity, now time.Time) FeedRow {
	return FeedRow{
		Clock: a.At.UTC().Format("15:04:05"), ISO: a.At.UTC().Format("2006-01-02T15:04:05Z"),
		Ago: short(now.Sub(a.At)), Tool: a.Tool, Summary: a.Summary,
	}
}

// beatText is "14:19:05 · 2m ago".
func beatText(at, now time.Time) string {
	return at.UTC().Format("15:04:05") + " · " + short(now.Sub(at)) + " ago"
}

// AddActivity adds what the hook events know: the liveness line, the
// latest event, the last prompt, the feed, and the event times merged into
// the heartbeat strip and the last beat (so the strip shows real work, not
// only claim renewals). live may be nil (no session was ever bound).
func (p *AgentPane) AddActivity(live *model.Liveness, feed model.Feed, now time.Time) {
	if live != nil {
		v := BuildLiveness(*live, now)
		p.Live = &v
	}
	for _, a := range feed.Recent {
		p.Feed = append(p.Feed, feedRow(a, now))
	}
	if len(p.Feed) > 0 {
		p.Now = &p.Feed[0]
	}
	if feed.Prompt != nil {
		r := feedRow(*feed.Prompt, now)
		p.Prompt = &r
	}
	if len(feed.Beats) == 0 {
		return
	}
	if p.Slots == nil {
		p.Slots = make([]bool, heartbeatSlots)
	}
	start := now.Add(-heartbeatSlots * slotWidth)
	for _, b := range feed.Beats {
		if i := int(b.Sub(start) / slotWidth); i >= 0 && i < heartbeatSlots {
			p.Slots[i] = true
		}
		if b.After(p.beatAt) {
			p.beatAt = b
		}
	}
	if !p.beatAt.IsZero() {
		p.LastBeat = beatText(p.beatAt, now)
	}
}

// feedTitle is the tooltip of a feed row: the whole "Tool summary" text,
// because the row itself is cut to one line.
func feedTitle(r FeedRow) string {
	if r.Summary == "" {
		return r.Tool
	}
	return r.Tool + " " + r.Summary
}

// nowLabel names the "Now" row: a Stop event is the end of an assistant
// turn — the agent waits for the person, the session goes on.
func nowLabel(r FeedRow) string {
	if r.Tool == "stop" {
		return "waiting"
	}
	return "doing"
}
