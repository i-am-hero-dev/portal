package agentmsg

import "context"

type stepKey struct{}

// WithStep sets Message.Step of the direct message that is stored with ctx, as WithSettles
// does: the hand-outs of one step to one session are counted by it.
func WithStep(ctx context.Context, step string) context.Context {
	return context.WithValue(ctx, stepKey{}, step)
}

// StepFrom is the step of WithStep, "" when it was not called.
func StepFrom(ctx context.Context) string {
	step, _ := ctx.Value(stepKey{}).(string)
	return step
}
