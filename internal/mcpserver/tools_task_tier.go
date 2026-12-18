package mcpserver

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
)

// TaskTierView is the tier block of get_task: the effective tier with its
// flags, the three stored values, the actual state, a mismatch mark and the
// history. Only the owner can write any of it (the web page), and an agent
// never can: there is no tool for it on purpose.
type TaskTierView struct {
	// Effective names the tiers in force for the task ("fix"), empty when
	// there is none; From says whose value it is: owner, actual, predicted.
	Effective []string `json:"effective"`
	From      string   `json:"from"`
	// Known: the effective tier can be trusted for gating. False while the
	// actual is pending or unavailable, when a name is no longer in the set,
	// and when there is no tier; a tier gate holds on unknown.
	Known bool `json:"known"`
	// NotInSet lists effective names the set in force no longer has.
	NotInSet    []string `json:"not_in_set,omitempty"`
	Automerge   bool     `json:"automerge"`
	PersonCheck bool     `json:"person_check"`
	Split       bool     `json:"split"`
	Predicted   string   `json:"predicted,omitempty"`
	Owner       string   `json:"owner,omitempty"`
	// Actual is the set computed from the diff, with its state: pending,
	// complete, unavailable or not_applicable.
	Actual      []string `json:"actual"`
	ActualState string   `json:"actual_state"`
	// Mismatch: the complete actual set differs from the predicted tier.
	// Information only: it blocks nothing.
	Mismatch bool `json:"mismatch"`
	// SetSource and SetVersion say which tier set the answer was read under.
	SetSource  string           `json:"set_source"`
	SetVersion string           `json:"set_version,omitempty"`
	History    []TierChangeView `json:"history,omitempty"`
}

// TierChangeView is one history entry, newest last.
type TierChangeView struct {
	Kind    string   `json:"kind"`
	Names   []string `json:"names,omitempty"`
	State   string   `json:"state,omitempty"`
	By      string   `json:"by"`
	ByName  string   `json:"by_name,omitempty"`
	At      string   `json:"at"`
	Reason  string   `json:"reason,omitempty"`
	Source  string   `json:"source,omitempty"`
	Version string   `json:"version,omitempty"`
	SHAs    []string `json:"shas,omitempty"`
}

// tierView builds the tier block of t; nil when tiers are not wired or the
// project has no confirmed repo (then the task has no tier at all).
func (s *Server) tierView(ctx context.Context, t *model.Task) *TaskTierView {
	if s.tiers == nil {
		return nil
	}
	views, err := s.tiers.TaskViews(ctx, []*model.Task{t})
	if err != nil {
		s.cfg.Logger.Warn("resolve task tier", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	v := views[0]
	if !v.Effective.Applies {
		return nil
	}
	out := &TaskTierView{
		Effective: v.Effective.Names, From: v.Effective.From, Known: v.Effective.Known, NotInSet: v.Effective.NotInSet,
		Automerge: v.Effective.Flags.Automerge, PersonCheck: v.Effective.Flags.PersonCheck, Split: v.Effective.Flags.Split,
		Predicted: v.Values.Predicted, Owner: v.Values.Owner,
		Actual: nonNil(v.Values.Actual.Names), ActualState: v.Values.Actual.StateOrPending(),
		Mismatch: v.Effective.Mismatch, SetSource: v.Source, SetVersion: v.Version,
	}
	for i := range v.Values.History {
		c := &v.Values.History[i]
		out.History = append(out.History, TierChangeView{
			Kind: c.Kind, Names: c.Names, State: c.State, By: c.By, ByName: c.ByName, At: c.At.Format(time.RFC3339),
			Reason: c.Reason, Source: c.Source, Version: c.Version, SHAs: c.SHAs,
		})
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// filterTier keeps the tasks whose effective tier is name; "unknown" keeps the
// ones without a known tier. An empty name keeps everything. A failure to
// resolve keeps nothing rather than showing tasks that may not match.
func (s *Server) filterTier(ctx context.Context, tasks []*model.Task, name string) []*model.Task {
	if name == "" || s.tiers == nil {
		return tasks
	}
	views, err := s.tiers.TaskViews(ctx, tasks)
	if err != nil {
		s.cfg.Logger.Warn("resolve task tiers for the list filter", zap.Error(err))
		return nil
	}
	out := make([]*model.Task, 0, len(tasks))
	for i, t := range tasks {
		if views[i].Effective.Matches(name) {
			out = append(out, t)
		}
	}
	return out
}
