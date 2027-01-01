package mcpserver

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// Reactions reads the automatic reviews of a task and takes the verdict of the
// Codex session one was asked of.
type Reactions interface {
	reaction.ByTask
	task.StandingBacks
	// Requests lists every codex record of the task, however many there are.
	Requests(ctx context.Context, taskID bson.ObjectID) ([]reaction.Record, error)
	// Settle answers reaction.ErrNotWaiting when the review is over.
	Settle(ctx context.Context, q *reaction.Request, rv *taskmodel.Review, round int) error
	// Accept is called before a verdict is stored, see reaction.Asked.
	Accept(ctx context.Context, q *reaction.Request) (*reaction.Request, error)
	// End cancels the request with that review id, if it still waits, see reaction.Asked.
	End(ctx context.Context, taskID bson.ObjectID, reviewID string) (*reaction.Request, error)
	// Told says that the commit got its verdict from another review.
	Told(ctx context.Context, taskID bson.ObjectID, sha string) error
}

// ReactionView is an automatic review of a hand-over, in get_task. The verdict
// itself is in reviews.
type ReactionView struct {
	Review string `json:"review" jsonschema:"check, security or codex"`
	Repo   string `json:"repo"`
	SHA    string `json:"sha" jsonschema:"the commit under review"`
	State  string `json:"state" jsonschema:"requested, ok, back, failed or expired (the last two: no reviewer gave a verdict)"`
	Holds  string `json:"holds" jsonschema:"what waits for its ok: none, merge, close or both"`
	Reason string `json:"reason,omitempty"`
	// Stale: a newer commit was handed over and is reviewed instead.
	Stale bool   `json:"stale,omitempty"`
	Model string `json:"model,omitempty"`
	// Session is the Codex session asked last.
	Session string     `json:"session,omitempty" jsonschema:"codex: the session asked; only it can answer. None while no Codex session is open"`
	Since   time.Time  `json:"since"`
	Ended   *time.Time `json:"ended,omitempty"`
	Tried   int        `json:"tried,omitempty" jsonschema:"how many reviewers were asked"`
	Source  string     `json:"asked_by" jsonschema:"project (reviews every hand-over) or tier"`
}

// taskReactions lists the automatic reviews. A read error leaves them out (the
// task itself still answers) and is logged.
func (s *Server) taskReactions(ctx context.Context, taskID string) []ReactionView {
	if s.cfg.Reactions == nil {
		return nil
	}
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil
	}
	rs, err := s.cfg.Reactions.ByTask(ctx, id)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("automatic reviews of the task", zap.String("task", taskID), zap.Error(err))
		return nil
	}
	return reactionViews(rs)
}

func reactionViews(rs []reaction.Record) []ReactionView {
	out := make([]ReactionView, 0, len(rs))
	for i := range rs {
		r := &rs[i]
		v := ReactionView{
			Review: r.Review, Repo: r.Repo, SHA: r.SHA, State: r.State, Holds: r.Holds, Reason: r.Reason, Stale: r.Stale,
			Since: r.CreatedAt, Ended: r.EndedAt, Tried: len(r.Attempts), Source: r.Source,
		}
		if a := r.Last(); a != nil {
			v.Model, v.Session = a.Model, a.Session
		}
		out = append(out, v)
	}
	return out
}
