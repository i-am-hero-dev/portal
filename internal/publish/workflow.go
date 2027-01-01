package publish

import (
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
)

// Names of the workflow and its activities.
const (
	WorkflowName      = "PublishLibrary"
	StartActivity     = "PublishStartCheck"
	CheckActivity     = "PublishReadCheck"
	TagActivity       = "PublishTag"
	PublishedActivity = "PublishIsOut"
	TellActivity      = "PublishTell"
)

// How long the check and the library's own workflow may take, and how often each
// is looked at. GitHub tells iamhero nothing about runs of workflows.
const (
	lookEvery  = 30 * time.Second
	checkLooks = 120 // an hour: the runners may be busy
	outLooks   = 60  // half an hour
)

// refused is the type of an error that no retry mends; its text is for the task.
const refused = "PublishRefused"

// Input names the question whose answer is the permission.
type Input struct {
	TenantID, TaskID, QuestionID string
	// Yes is made anew for each press of the owner and names the check it starts.
	Yes string
}

func newInput(tenantID, taskID, questionID string) Input {
	return Input{TenantID: tenantID, TaskID: taskID, QuestionID: questionID, Yes: bson.NewObjectID().Hex()}
}

// endID is the id of the comment that tells how the run for this yes ended. A run from
// an older hub has no yes: it gets a new id.
func (in *Input) endID() bson.ObjectID {
	id, err := bson.ObjectIDFromHex(in.Yes)
	if err != nil {
		return bson.NewObjectID()
	}
	return id
}

// Publish checks, tags and tells. Every end but one is written on the task: when
// the owner's answer was not stored there is nothing to do and nothing to say.
func Publish(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 2 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 8},
	})
	var asked *taskmodel.Publish
	err := workflow.ExecuteActivity(ctx, StartActivity, in).Get(ctx, &asked)
	if err != nil {
		return tell(ctx, in, &End{Why: why("The check did not start: ", err)})
	}
	if asked == nil {
		return nil
	}
	var run *Run
	for range checkLooks {
		if err = workflow.ExecuteActivity(ctx, CheckActivity, in).Get(ctx, &run); err != nil {
			return tell(ctx, in, &End{Why: why("The check could not be read: ", err)})
		}
		if run != nil && run.Done {
			break
		}
		if err = workflow.Sleep(ctx, lookEvery); err != nil {
			return err
		}
	}
	switch {
	case run == nil || !run.Done:
		return tell(ctx, in, &End{Run: run, Why: "The check did not finish within an hour."})
	case !run.OK:
		return tell(ctx, in, &End{Run: run, Why: "The check did not pass. Its log says what it found."})
	}
	if err = workflow.ExecuteActivity(ctx, TagActivity, in).Get(ctx, nil); err != nil {
		return tell(ctx, in, &End{Run: run, Why: why("The tag was not put: ", err)})
	}
	for range outLooks {
		out := false
		if err = workflow.ExecuteActivity(ctx, PublishedActivity, in).Get(ctx, &out); err != nil {
			return tell(ctx, in, &End{Run: run, Tagged: true, Why: why("Whether the release is out could not be read: ", err)})
		}
		if out {
			return tell(ctx, in, &End{Run: run, Tagged: true, Out: true})
		}
		if err = workflow.Sleep(ctx, lookEvery); err != nil {
			return err
		}
	}
	return tell(ctx, in, &End{Run: run, Tagged: true, Why: "The library's own workflow made no release within half an hour."})
}

func tell(ctx workflow.Context, in Input, end *End) error {
	return workflow.ExecuteActivity(ctx, TellActivity, in, end).Get(ctx, nil)
}

// why tells a failure without Temporal's wrapping. A refusal says itself what is
// wrong; step names what failed otherwise.
func why(step string, err error) string {
	var app *temporal.ApplicationError
	text := err.Error()
	if errors.As(err, &app) {
		if text = app.Message(); app.Type() == refused {
			step = ""
		}
	}
	return step + strings.TrimSuffix(text, ".") + "."
}

// Register registers the workflow on the waiter.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Publish, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.StartCheck, activity.RegisterOptions{Name: StartActivity})
	w.RegisterActivityWithOptions(a.ReadCheck, activity.RegisterOptions{Name: CheckActivity})
	w.RegisterActivityWithOptions(a.Tag, activity.RegisterOptions{Name: TagActivity})
	w.RegisterActivityWithOptions(a.IsOut, activity.RegisterOptions{Name: PublishedActivity})
	w.RegisterActivityWithOptions(a.Tell, activity.RegisterOptions{Name: TellActivity})
}
