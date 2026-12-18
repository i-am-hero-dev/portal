package taskreview

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	llmmodel "iamhero.dev/internal/llm/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// world is one task, its project and everything the reviewer touches, in memory.
type world struct {
	t        *taskmodel.Task
	proj     *projectmodel.Project
	answers  []string // the model's replies, in order
	asked    int
	prompts  []string
	updates  []*task.UpdateInput
	comments []string
	today    int // slots other work already holds today
	held     map[string]bool
	llmErr   error
	storeErr error
	// beforeSwap and updateErr let a test change the world between steps.
	beforeSwap func()
	updateErr  error
}

func newWorld() *world {
	pid := bson.NewObjectID()
	return &world{
		t: &taskmodel.Task{
			ID: bson.NewObjectID(), Key: "DEMO-60", ProjectID: pid, Status: taskmodel.StatusTodo, Title: "Render intro", Description: "Render the intro",
			PRDReview: &taskmodel.PRDReview{State: taskmodel.PRDReviewPending, Gen: "g1", At: time.Now()},
		},
		proj: &projectmodel.Project{ID: pid, Name: "Demo", PRD: "We make short videos for solo creators."},
	}
}

func (w *world) reviewer() *Reviewer {
	return &Reviewer{Tasks: w, Comments: w, Projects: w, Store: w, Budget: w, LLM: w, Log: zap.NewNop()}
}

func (w *world) input() Input { return Input{TenantID: "t1", TaskID: w.t.ID.Hex(), Gen: "g1"} }

// Tasks.
func (w *world) GetByID(ctx context.Context, _ string) (*taskmodel.Task, error) {
	if tenant.Get(ctx) == "" {
		return nil, errors.New("no tenant")
	}
	cp := *w.t
	rev := *w.t.PRDReview
	cp.PRDReview = &rev
	return &cp, nil
}

func (w *world) Update(_ context.Context, _ string, in *task.UpdateInput) (*taskmodel.Task, error) {
	if w.updateErr != nil {
		return nil, w.updateErr
	}
	w.updates = append(w.updates, in)
	if in.Status != nil {
		w.t.Status = *in.Status
	}
	if in.Description != nil {
		w.t.Description = *in.Description
	}
	if in.Title != nil {
		w.t.Title = *in.Title
	}
	return w.t, nil
}

// Comments.
func (w *world) CreateTyped(_ context.Context, _, body, _ string) (*taskmodel.Comment, error) {
	w.comments = append(w.comments, body)
	return &taskmodel.Comment{}, nil
}

// Projects.
func (w *world) FindByID(context.Context, bson.ObjectID) (*projectmodel.Project, error) {
	return w.proj, nil
}

// Store: a compare-and-set on the pending review of one gen, like the database.
func (w *world) SettlePRDReview(_ context.Context, _ bson.ObjectID, gen string, to *taskmodel.PRDReview) (bool, error) {
	if w.storeErr != nil {
		return false, w.storeErr
	}
	if w.t.PRDReview.Gen != gen || w.t.PRDReview.State != taskmodel.PRDReviewPending {
		return false, nil
	}
	to.Gen = gen
	w.t.PRDReview = to
	return true, nil
}

func (w *world) MarkPRDReviewApplied(_ context.Context, _ bson.ObjectID, gen string) error {
	if w.t.PRDReview.Gen == gen {
		w.t.PRDReview.Applied = true
	}
	return nil
}

// Reserve and Release are the fake day list of holders: a holder has at most
// one slot, and it refuses a new holder at the limit like the real one.
func (w *world) Reserve(_ context.Context, _ time.Time, limit int, holder string) (bool, error) {
	if w.held[holder] {
		return true, nil
	}
	if w.used() >= limit {
		return false, nil
	}
	if w.held == nil {
		w.held = map[string]bool{}
	}
	w.held[holder] = true
	return true, nil
}

func (w *world) Release(_ context.Context, _ time.Time, holder string) error {
	delete(w.held, holder)
	return nil
}

// used is the slots taken today: the ones other work already holds (today)
// and the ones held by this test's reviews.
func (w *world) used() int { return w.today + len(w.held) }

// LLM.
func (w *world) Complete(_ context.Context, req *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
	if w.llmErr != nil {
		return nil, w.llmErr
	}
	w.prompts = append(w.prompts, req.Messages[0].Content)
	reply := w.answers[min(w.asked, len(w.answers)-1)]
	w.asked++
	return &llmmodel.CompletionResponse{Content: reply}, nil
}

func (w *world) StreamComplete(context.Context, *llmmodel.CompletionRequest, llmmodel.StreamCallback) (*llmmodel.StreamResult, error) {
	return nil, errors.New("not used")
}

func (w *world) Close() error { return nil }

// SwapPRDReview is the compare-and-set of the owner's decisions: it writes only
// while the stored review is of run gen and in one of the from states.
func (w *world) SwapPRDReview(_ context.Context, _ bson.ObjectID, gen string, from []string, to *taskmodel.PRDReview) (bool, error) {
	if w.storeErr != nil {
		return false, w.storeErr
	}
	if w.t.PRDReview.Gen != gen || !slices.Contains(from, w.t.PRDReview.State) {
		return false, nil
	}
	if w.beforeSwap != nil {
		w.beforeSwap()
	}
	to.Gen = gen
	w.t.PRDReview = to
	return true, nil
}
