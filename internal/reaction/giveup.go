package reaction

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// endAndName is End, and names the run of attempt n: "" when the record has it no more.
func (v *Reviewer) endAndName(ctx context.Context, id bson.ObjectID, n int, problem string) (string, error) {
	r, err := asLaunched(ctx, v.Records, id)
	var renewed *renewedError
	if errors.As(err, &renewed) {
		return "", nil // the next step of the workflow meets it
	}
	if err != nil {
		return "", err
	}
	run := ""
	if n < len(r.Attempts) {
		run = r.Attempts[n].RunID.Hex()
	}
	return run, v.End(ctx, id, n, problem)
}

// giveUp ends the review without a verdict. The store refuses it when the reviewer of seen
// was put aside: the commit was replaced and came back, and the launch starts it anew.
func giveUp(ctx workflow.Context, in Input, seen, state, reason string) error {
	of := in
	of.Seen = seen
	if err := workflow.ExecuteActivity(ctx, giveUpActivity, of, state, reason).Get(ctx, nil); err != nil {
		return err
	}
	if workflow.GetVersion(ctx, "anew-after-give-up", workflow.DefaultVersion, 1) == workflow.DefaultVersion {
		return finish(ctx, in)
	}
	return afterOver(ctx, WorkflowName, in)
}

// registerEnds registers the activities that close an attempt and give a review up.
func (k *Worker) registerEnds(reg func(name string, f any)) {
	reg(endActivity, func(ctx context.Context, in Input, n int, problem string) (run string, err error) {
		err = withRecord(ctx, in, func(ctx context.Context, id bson.ObjectID) error {
			run, err = k.Reviewer.endAndName(ctx, id, n, problem)
			return err
		})
		return run, err
	})
	reg(giveUpActivity, func(ctx context.Context, in Input, state, reason string) error {
		return withRecord(ctx, in, func(ctx context.Context, id bson.ObjectID) error {
			seen, err := seenRun(in.Seen)
			if err != nil {
				return err
			}
			_, err = k.Reviewer.Records.GiveUp(ctx, id, seen, state, reason)
			return err
		})
	})
}

// seenRun reads Input.Seen; zero = no reviewer was ended. What cannot be read is refused: a
// give up without it would not see that the reviewer was put aside.
func seenRun(seen string) (bson.ObjectID, error) {
	if seen == "" {
		return bson.NilObjectID, nil
	}
	id, err := bson.ObjectIDFromHex(seen)
	if err != nil || id.IsZero() {
		return bson.NilObjectID, temporal.NewNonRetryableApplicationError("bad run of the last reviewer", "BadInput", err)
	}
	return id, nil
}
