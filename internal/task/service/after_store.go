package service

import (
	"context"
	"time"

	"iamhero.dev/pkg/answerby"
)

// effectsTimeout bounds what follows a write while nobody waits for it.
const effectsTimeout = 10 * time.Second

// recovering is ctx for what takes back a stored close. A caller that waits by a deadline gets a
// new limit: the one that ran out must not keep a close that nobody confirmed.
func recovering(ctx context.Context) (context.Context, context.CancelFunc) {
	if !answerby.Waits(ctx) {
		return ctx, func() {}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), effectsTimeout)
}

// persistAnew is persist for what takes back a stored close: each try has a limit of its own, so
// that one write that stalls does not leave the others with none.
func persistAnew(ctx context.Context, step func(ctx context.Context) error) error {
	return persist(ctx, func(ctx context.Context) error {
		ctx, cancel := recovering(ctx)
		defer cancel()
		return step(ctx)
	})
}

// afterStore runs what follows a stored write, which the end of the request does not stop. For a
// caller that waits only until a deadline it runs beside, with a limit of its own.
func (s *TaskService) afterStore(ctx context.Context, effects func(context.Context)) {
	if !answerby.Waits(ctx) {
		effects(context.WithoutCancel(ctx))
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), effectsTimeout)
	go func() {
		defer cancel()
		effects(ctx)
	}()
}
