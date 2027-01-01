package mcpserver

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/logctx"
)

// CIView is how the check of a pull request ended at its last commit. A run that was
// cancelled or skipped is no result.
type CIView struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Commit string `json:"commit"`
	// Base and Tested are the commit of the base branch and the merge that was tested.
	Base        string `json:"base,omitempty"`
	Tested      string `json:"tested,omitempty"`
	Check       string `json:"check"`
	State       string `json:"state"` // passed or failed
	Started     string `json:"started_at"`
	Seconds     int    `json:"seconds"`
	FailedTest  string `json:"failed_test,omitempty"`
	FailedError string `json:"failed_error,omitempty"`
	URL         string `json:"url,omitempty"`
}

// taskCI lists them. A read error leaves them out (the task itself still answers) and is
// logged.
func (s *Server) taskCI(ctx context.Context, taskID bson.ObjectID) []CIView {
	if s.cfg.Deliveries == nil {
		return nil
	}
	d, err := s.cfg.Deliveries.Get(ctx, taskID)
	if err != nil {
		if !errors.Is(err, delivery.ErrNotFound) {
			logctx.L(ctx, s.cfg.Logger).Warn("check of the pull requests of a task", zap.String("task", taskID.Hex()), zap.Error(err))
		}
		return nil
	}
	return ciViews(d)
}

func ciViews(d *deliverymodel.Delivery) []CIView {
	var out []CIView
	for i := range d.PRs {
		p := &d.PRs[i]
		r := p.CI
		if r == nil {
			continue
		}
		v := CIView{
			Repo: p.Repo, Number: p.Number, Commit: p.HeadSHA, Base: r.Base, Tested: r.Tested, Check: r.Check, State: "passed",
			Started: r.StartedAt.UTC().Format(time.RFC3339), Seconds: int(r.EndedAt.Sub(r.StartedAt).Seconds()), URL: r.URL,
		}
		if !r.Passed {
			v.State, v.FailedTest, v.FailedError = "failed", r.Failed, r.Error
		}
		out = append(out, v)
	}
	return out
}
