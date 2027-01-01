package tags

import (
	"strings"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Pipeline is the tag key that picks an auto run's pipeline:
// `pipeline:review@v1`. Without it a run uses model.DefaultPipeline.
const Pipeline = "pipeline"

// ReadOnlyPipeline is the runner's check@v1: verify on the default branch
// and one review of committed work.
const ReadOnlyPipeline = "check@v1"

// RunPipeline returns the pipeline the task's tag names; without a tag,
// check@v1 for a task in review, else "" (the default pipeline).
// Like a template, the tag must be the owner's: a pipeline decides which
// checks and reviews a run gets, so an agent or a webhook tagging the task
// must not choose it. A name no runner has is allowed here: the run then
// waits and its line says which pipeline is missing.
func RunPipeline(t *taskmodel.Task) (string, error) {
	name := ""
	for _, tg := range t.Tags {
		if tg.Key != Pipeline {
			continue
		}
		if name != "" {
			return "", errx.Validation("the task has more than one pipeline: tag")
		}
		name = strings.ToLower(tg.Value)
	}
	if name == "" {
		// A task in review is finished work: an agent run on it can only
		// check that work, so without an explicit tag it is the check.
		if t.WorkStatus() == taskmodel.StatusReview {
			return ReadOnlyPipeline, nil
		}
		return "", nil
	}
	if !model.PipelineRe.MatchString(name) {
		return "", errx.Validation("pipeline:" + name + " is not a pipeline name (name@vN, e.g. review@v1)")
	}
	// ReadOnlyPipeline only reviews: it pushes nothing and changes no
	// status, so who tagged it does not matter (starting a run still needs
	// an owner token). The owner tags it from a Claude session too.
	if name == ReadOnlyPipeline {
		return name, nil
	}
	by := ""
	for _, c := range t.TagHistory {
		if c.Key == Pipeline && !c.Removed && strings.EqualFold(c.Value, name) {
			by = c.By
		}
	}
	if by != ownerName {
		who := by
		if who == "" {
			who = "someone else"
		}
		return "", errx.Forbidden("pipeline:" + name + " was tagged by " + who + "; tag it yourself to run with that pipeline")
	}
	return name, nil
}
