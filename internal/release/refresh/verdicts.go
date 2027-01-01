package refresh

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// verdictTime bounds what this may add to the request that posted a review.
const verdictTime = 300 * time.Millisecond

// Verdicts has the branch of a repo read after a review verdict, for the verdict
// may let a commit ship. Only for repos that iamhero tags or tests: elsewhere
// nothing waits for it. One that is lost is made up for by the hourly read.
type Verdicts struct {
	Repos []string // owner/name, lower-case
	Lines release.AllLines
	Start func(ctx context.Context, repo string) error
	Log   *zap.Logger
}

// Publisher looks at each event after next published it.
func (v *Verdicts) Publisher(next event.Publisher) event.Publisher {
	if len(v.Repos) == 0 {
		return next
	}
	return &verdictPublisher{next, v}
}

type verdictPublisher struct {
	event.Publisher
	v *Verdicts
}

// Publish implements event.Publisher.
func (p *verdictPublisher) Publish(ctx context.Context, e *eventmodel.Event) error {
	err := p.Publisher.Publish(ctx, e)
	if isVerdict(e) {
		p.v.read(ctx, e.TenantID)
	}
	return err
}

func isVerdict(e *eventmodel.Event) bool {
	var c struct {
		Type string `json:"type"`
	}
	return e.EventType == "task.comment.created" && json.Unmarshal(e.Data, &c) == nil && c.Type == taskmodel.CommentReview
}

func (v *Verdicts) read(ctx context.Context, tenantID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), verdictTime)
	defer cancel()
	for _, repo := range v.Repos {
		lines, err := v.Lines.OfRepo(ctx, repo)
		if err == nil && slices.ContainsFunc(lines, func(l model.Line) bool { return l.TenantID == tenantID }) {
			err = v.Start(ctx, repo)
		}
		if err != nil {
			logctx.L(ctx, v.Log).Warn("release: branch not read after a verdict", zap.String("repo", repo), zap.Error(err))
		}
	}
}
