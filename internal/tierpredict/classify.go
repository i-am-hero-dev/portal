package tierpredict

import (
	"context"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Classification is one model reading of a task, with what it cost.
type Classification struct {
	Answer          *Answer
	InTok, OutTok   int64
	Model           string
	Skipped, Reason string // Skipped is why the model was not asked
}

// Classify asks the model about t exactly as a prediction run does (the same
// rules, prompt, validation and retries) and returns the answer, without
// writing anything: no run, no task change. It exists for the eval run that
// measures agreement with the owner's labels.
func (p *Predictor) Classify(ctx context.Context, t *taskmodel.Task, set tasktier.Set) (*Classification, error) {
	if why := Skip(t); why != "" {
		return &Classification{Skipped: why}, nil
	}
	ans, used, err := p.ask3(ctx, t, set)
	c := &Classification{Answer: ans, InTok: used.inTok, OutTok: used.outTok, Model: used.model}
	return c, err
}
