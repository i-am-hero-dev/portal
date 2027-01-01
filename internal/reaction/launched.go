package reaction

import "go.temporal.io/sdk/workflow"

// launchSignal tells a review that runs that its record was launched again.
const launchSignal = "launched"

// launched takes the launches that came so far and reports whether there was one.
func launched(ctx workflow.Context) bool {
	signals, was := workflow.GetSignalChannel(ctx, launchSignal), false
	for signals.ReceiveAsync(nil) {
		was = true
	}
	return was
}

// afterOver ends the workflow name of a record that was settled or replaced. The commit of
// a replaced one can be the current one again by now: the launch for that found this
// workflow still there, so the review starts anew. Of a settled record that does nothing.
func afterOver(ctx workflow.Context, name string, in Input) error {
	if err := finish(ctx, in); err != nil {
		return err
	}
	if launched(ctx) {
		return workflow.NewContinueAsNewError(ctx, name, in)
	}
	return nil
}
