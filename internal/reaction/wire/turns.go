package wire

import (
	"context"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task/followup"
	"iamhero.dev/pkg/errx"
)

// NewTurns is the lock of the hub for the verdicts of a task; nil without Redis.
func NewTurns(rdb *redis.Client, log *zap.Logger) reaction.Turns {
	if rdb == nil {
		return nil
	}
	return followup.NewNamedLock(rdb, log.Named("review-turns"), "review:lock:", "another verdict of this task is being stored: post yours again. Nothing was stored")
}

// runnerWait outlasts the lease of a lock whose holder died, and ends before the runner
// gives up on its post.
const runnerWait = 32 * time.Second

// ForRunners waits longer for the turn: a runner posts its verdict once.
func ForRunners(turns reaction.Turns) reaction.Turns {
	if turns == nil {
		return nil
	}
	return patient{turns}
}

type patient struct{ turns reaction.Turns }

// Do asks again while work has not run and the turn is another's.
func (p patient) Do(ctx context.Context, key string, work func(context.Context) error) error {
	waiting, cancel := context.WithTimeout(ctx, runnerWait)
	defer cancel()
	for {
		ran := false
		err := p.turns.Do(ctx, key, func(ctx context.Context) error {
			ran = true
			return work(ctx)
		})
		var e *errx.Error
		if ran || !errors.As(err, &e) || e.Kind() != errx.KindConflict || waiting.Err() != nil {
			return err
		}
	}
}
