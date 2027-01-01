package mcpserver

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// HoldView says that a task is on hold and what it waits for.
type HoldView struct {
	// Text is all reasons in words: "waits for DEMO-12 and the deploy of a1b2c3d4".
	Text    string             `json:"text"`
	Reasons []model.HeldReason `json:"reasons,omitempty"`
	// BackTo is the workflow status the task goes back to.
	BackTo string `json:"back_to"`
}

// HoldChangeView is one line of hold_log.
type HoldChangeView struct {
	Action string `json:"action"` // hold, lift, or ended: what it waited for is there
	By     string `json:"by"`
	At     string `json:"at"`
	Text   string `json:"text,omitempty"`
}

// addHolds sets the reasons of Hold, and ReviewWaits, of views, which show some
// or all of tasks, with one batched read. A failure is logged and the answer goes
// out without them.
func (s *Server) addHolds(ctx context.Context, tasks []*model.Task, views []TaskView) {
	if s.cfg.Holds == nil || len(views) == 0 {
		return
	}
	held, err := s.cfg.Holds.Holds(ctx, tasks)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("what tasks wait for is unavailable", zap.Error(err))
		return
	}
	byID := make(map[string]*task.Held, len(held))
	for id, h := range held {
		byID[id.Hex()] = h
	}
	for i := range views {
		h := byID[views[i].ID]
		if h == nil {
			continue
		}
		if h.Review != nil {
			views[i].ReviewWaits = h.Review.Text()
		}
		if views[i].Hold != nil && len(h.Reasons) > 0 {
			views[i].Hold.Text, views[i].Hold.Reasons = holdText(h.Reasons), h.Reasons
		}
	}
}

// holdView is the hold of t without its reasons; nil when t is not on hold.
func holdView(t *model.Task) *HoldView {
	if t.Status != model.StatusHold {
		return nil
	}
	return &HoldView{Text: "waits for something this token cannot see", BackTo: t.HeldFrom}
}

func holdText(reasons []model.HeldReason) string {
	words := make([]string, 0, len(reasons))
	for i := range reasons {
		words = append(words, reasons[i].Words())
	}
	return "waits for " + strings.Join(words, " and ")
}

func holdLogView(log []model.HeldChange) []HoldChangeView {
	var out []HoldChangeView
	for i := len(log) - 1; i >= 0 && len(out) < historyLimit; i-- {
		v := HoldChangeView{Action: "hold", By: log[i].By, At: log[i].At.UTC().Format(time.RFC3339), Text: log[i].Text}
		switch {
		case log[i].Lifted:
			v.Action = "lift"
		case log[i].Ended:
			v.Action = "ended"
		}
		out = append(out, v)
	}
	return out
}

// heldLast moves the tasks on hold behind the ready ones; both keep their order.
func heldLast(views []TaskView) {
	slices.SortStableFunc(views, func(a, b TaskView) int { //nolint:gocritic // the callback type is fixed
		switch {
		case (a.Hold == nil) == (b.Hold == nil):
			return 0
		case a.Hold == nil:
			return -1
		}
		return 1
	})
}

// setHold turns status "hold" into a hold: nobody can set it without a reason.
func setHold(upd *task.UpdateInput, in *UpdateTaskIn) {
	upd.LiftHold = in.LiftHold
	if in.Status == nil || *in.Status != model.StatusHold {
		return
	}
	upd.Hold = &task.HoldInput{Kind: in.HoldKind, Ref: in.HoldRef, Until: in.HoldUntil}
	if in.Reason != nil {
		upd.Hold.Text = *in.Reason
	}
	upd.Status, upd.Reason = nil, nil
}

// taskOutWithHold is taskOut with what the task waits for.
func (s *Server) taskOutWithHold(ctx context.Context, key string) (*mcp.CallToolResult, TaskOut, error) {
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return nil, TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	one := []TaskView{s.view(ctx, t, idx, true)}
	s.addHolds(ctx, []*model.Task{t}, one)
	return nil, TaskOut{Task: one[0]}, nil
}
