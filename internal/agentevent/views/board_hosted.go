package views

import (
	"cmp"
	"time"

	"iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	spendviews "iamhero.dev/internal/spend/views"
)

// HostedView is an opened hosted run.
type HostedView struct {
	Run *runnermodel.Run
	Log []model.Activity
	Now time.Time
}

// hostedPrefix keeps the id of a run apart from those of sessions.
const hostedPrefix = "run-"

func hostedID(r *runnermodel.Run) string { return hostedPrefix + r.ID.Hex() }

// hostedShort tells runs of one title apart: the start of the agent's session id
// or, before it has one, the end of the run's id, whose start is only a time.
func hostedShort(r *runnermodel.Run) (short, full string) {
	if r.SessionID != "" {
		return shortSession(r.SessionID), r.SessionID
	}
	id := r.ID.Hex()
	return "run …" + id[len(id)-8:], id
}

func hostedURL(r *runnermodel.Run) string { return "/sessions/runs/" + r.ID.Hex() + "/detail" }

// hostedLast is when the run was heard of last: its computer calls in while it
// is live.
func hostedLast(r *runnermodel.Run) time.Time {
	if r.LastBeatAt != nil && r.LastBeatAt.After(r.UpdatedAt) {
		return *r.LastBeatAt
	}
	return r.UpdatedAt
}

// runIsLive keeps a run that has just ended beside the live ones for an hour, as
// a session that went quiet. An exited one has only its clean-up left.
func (v *AllSessionsView) runIsLive(r *runnermodel.Run) bool {
	return worksOn(r) || v.Now.Sub(r.UpdatedAt) < model.PausedWindow
}

func worksOn(r *runnermodel.Run) bool {
	return runnermodel.IsLive(r.State) && r.State != runnermodel.RunExited
}

// quietLine and quietChip: nobody has to look at the line.
const (
	quietLine = "t-sl-quiet"
	quietChip = "t-s-out"
)

func hostedState(r *runnermodel.Run, now time.Time) lineState {
	if label := r.LimitLabel(); label != "" && r.State == runnermodel.RunQueued {
		return lineState{Glyph: "◐", Class: quietLine, Label: r.State, Title: "It is " + label + " and then starts by itself.", Note: true, Chip: quietChip}
	} else if label != "" {
		return lineState{Glyph: "◐", Class: quietLine, Label: "at its limit", Title: "It is " + label + " and then goes on by itself.", Note: true, Chip: quietChip}
	}
	noPlace, waits := r.WaitsForPlace(now)
	switch need := r.HostedLabel(r.State == runnermodel.RunOffline); {
	case need == runnermodel.RunOffline:
		return lineState{Glyph: "!", Class: "t-sl-bad", Label: need, Title: "Its computer does not call in.", Chip: "t-s-red", Loud: true}
	case need == runnermodel.HostedStuck:
		return lineState{Glyph: "!", Class: "t-sl-bad", Label: "probably stuck", Title: "Its agent has made no progress for a while.", Chip: "t-s-red", Loud: true}
	case need != "":
		return lineState{Glyph: "◐", Class: "t-sl-wait", Label: need, Title: "Open the session page to answer it.", Chip: "t-s-amber", Loud: true}
	case r.State == runnermodel.RunQueued || r.State == runnermodel.RunPreparing:
		return lineState{Glyph: "◐", Class: quietLine, Label: r.State, Title: "It has not started yet.", Chip: quietChip}
	case r.WaitsForTick() && (r.CancelRequested || r.Orchestrator.FinishAt != nil):
		return lineState{Glyph: "◐", Class: quietLine, Label: "ending", Title: "It was asked to end.", Chip: quietChip}
	case r.WaitsForTick():
		return lineState{Glyph: "○", Class: quietLine, Label: "waits", Title: "It stays open and waits for the next event of the project.", Chip: quietChip}
	case waits:
		return lineState{Glyph: "○", Class: quietLine, Label: "waits for a place · " + wall(now.Sub(noPlace)), Said: true, Note: true, Chip: quietChip,
			Title: "It waits for a free place on " + cmp.Or(r.RunnerName, "its computer") + " since " + noPlace.UTC().Format("01-02 15:04 UTC") + ": the limit of runs of that computer is reached."}
	case worksOn(r):
		return lineState{Glyph: "●", Class: "t-sl-live", Label: r.State, Title: "Its agent works.", Chip: "t-s-green"}
	}
	return lineState{Glyph: "○", Class: quietLine, Label: "ended", Title: "The run is over.", Chip: quietChip}
}

func hostedKind(r *runnermodel.Run) string {
	switch {
	case r.Orchestrator != nil:
		return "the orchestrator itself"
	case r.Review != nil:
		return "a review"
	}
	return "a run of a task"
}

func hostedWhere(r *runnermodel.Run) string {
	return "hosted by the runner on " + cmp.Or(r.RunnerName, "a computer that is not known yet") + " · it has no terminal"
}

func (v *AllSessionsView) hostedLine(r *runnermodel.Run) line {
	last := hostedLast(r)
	l := line{
		ID: hostedID(r), DetailURL: hostedURL(r), Open: v.Open == hostedID(r),
		Name: cmp.Or(r.Title, hostedKind(r)), State: hostedState(r, v.Now), Task: r.TaskKey,
		Strip: r.Activity(v.Now), Wall: last.Sub(r.CreatedAt), Last: last, Ago: ago(v.Now, last),
		UsedTitle: hostedUsed(r), project: RunProject(r), kind: kindHosted,
	}
	l.Short, l.FullID = hostedShort(r)
	if r.Orchestrator != nil {
		l.Name = "Orchestrator"
	}
	if n := hostedTokens(r); n > 0 {
		l.Used = spendviews.Tokens(n)
	} else if r.Hosted.CostUSD > 0 {
		l.Used = spendviews.Money(r.Hosted.CostUSD)
	}
	return l
}

// RunProject is the key of the project a hosted run works for.
func RunProject(r *runnermodel.Run) string {
	if r.Orchestrator != nil && r.Orchestrator.ProjectKey != "" {
		return r.Orchestrator.ProjectKey
	}
	return model.ProjectKeyOf(r.TaskKey)
}

func hostedTokens(r *runnermodel.Run) int64 {
	var n int64
	for i := range r.Hosted.Usage {
		m := hostedModel(&r.Hosted.Usage[i])
		n += m.Total()
	}
	return n
}

func hostedModel(m *runnermodel.StepModel) model.ModelTokens {
	return model.ModelTokens{Model: m.Model, USD: m.USD, Priced: m.USD > 0,
		Tokens: model.Tokens{In: m.In, Out: m.Out, CacheRead: m.CacheRead, Cache5m: m.CacheWrite}}
}

func hostedUsed(r *runnermodel.Run) string {
	price := "no price reported"
	if r.Hosted.CostUSD > 0 {
		price = spendviews.Money(r.Hosted.CostUSD)
		if !r.Hosted.CostWhole {
			price = "at least " + price
		}
	}
	if n := hostedTokens(r); n > 0 {
		return spendviews.Tokens(n) + " tokens · " + price
	}
	return price + " · its agent reports no tokens"
}
