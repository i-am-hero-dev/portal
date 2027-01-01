package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// StartPipeline queues an agent run on the named pipeline. The caller has
// checked that the person's own token asks for it, so the name decides over
// the task's tag and the project's default. pin is as in StartOn. An agent can
// hold that token, so it cannot choose danger mode; it gets what the owner set
// for the project (projectDanger).
func (s *Runs) StartPipeline(ctx context.Context, taskID string, pin *bson.ObjectID, pipeline string) (*model.Run, error) {
	if !model.PipelineRe.MatchString(pipeline) {
		return nil, errx.Validation("pipeline must be a name such as codex-session@v1")
	}
	return s.queue(ctx, taskID, model.ModeAuto, func(r *model.Run) {
		r.PinnedRunnerID, r.Pipeline = pin, pipeline
		r.DangerChoice = projectDanger(model.ModeAuto, pipeline)
	})
}

// projectDanger leaves danger mode of a start by a token to the project's
// default. A run that cannot have the mode asks before it acts instead of being
// refused: the token cannot pick "ask first" as a person can.
func projectDanger(mode, pipeline string) model.DangerChoice {
	if model.DangerBlock(mode, pipeline) != "" {
		return model.DangerChoice{Value: model.DangerOff}
	}
	return model.DangerChoice{}
}

// pipelineFor is the pipeline of an agent run: the one picked for this start,
// else the owner's tag, else the project's default, else the built-in one.
func (s *Runs) pipelineFor(ctx context.Context, t *taskmodel.Task, picked string) (string, error) {
	p, err := s.wantedPipeline(ctx, t, picked)
	if err == nil && model.OnlyByHub(p) {
		return "", errOnlyByHub
	}
	return p, err
}

// errOnlyByHub: such a run needs a commit, or a repair that is reserved, and a record that waits for it.
var errOnlyByHub = errx.Validation(model.ReviewPipeline + ", " + model.CodexReviews + ", " + model.QAPipeline + " and " + model.RepairPipeline + " cannot be picked: iamhero starts them by itself; use " + tags.ReadOnlyPipeline)

func (s *Runs) wantedPipeline(ctx context.Context, t *taskmodel.Task, picked string) (string, error) {
	if picked != "" {
		// Finished work is checked, not worked on: only the owner's tag says otherwise.
		if t.WorkStatus() == taskmodel.StatusReview && picked != tags.ReadOnlyPipeline {
			return "", errx.Conflict("the task is in review: only " + tags.ReadOnlyPipeline + " can be picked for it")
		}
		return picked, nil
	}
	p, err := tags.RunPipeline(t)
	if err != nil {
		return "", err
	}
	if p == "" {
		if p, err = s.projectPipeline(ctx, t.ProjectID); err != nil {
			return "", err
		}
	}
	if p == "" {
		return model.DefaultPipeline, nil
	}
	return p, nil
}
