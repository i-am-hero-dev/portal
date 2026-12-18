package temporal

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/tenant"
)

// Embedder turns texts into vectors (embedding.Client).
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	Model() string
}

// Putter stores one task vector in the context's tenant (embedding.Store).
type Putter interface {
	Put(ctx context.Context, taskID bson.ObjectID, hash, model string, values []float32) error
}

// RegisterEmbed registers the Embed activity on a model worker: gpu-box
// (cmd/embed-worker) or the waiter's CPU worker. Same name on both, so the
// workflow only picks the queue.
func RegisterEmbed(w worker.Worker, e Embedder) {
	w.RegisterActivityWithOptions(func(ctx context.Context, in EmbedInput) ([][]float32, error) {
		// Another model's vectors are not comparable: refuse, never mix them.
		if in.Model != e.Model() {
			return nil, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("worker serves %q, batch wants %q", e.Model(), in.Model), "ModelMismatch", nil)
		}
		return e.Embed(ctx, in.Texts)
	}, activity.RegisterOptions{Name: EmbedActivity})
}

// RegisterStore registers the workflow and the Store activity on the waiter's
// main queue (it has Mongo).
func RegisterStore(w worker.Worker, p Putter) {
	w.RegisterWorkflowWithOptions(EmbedTasks, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(storeVectors(p), activity.RegisterOptions{Name: StoreActivity})
}

// storeVectors is the Store activity body, a named function so a test can
// call it without a worker.
func storeVectors(p Putter) func(ctx context.Context, in StoreInput) error {
	return func(ctx context.Context, in StoreInput) error {
		if len(in.Vectors) != len(in.Items) {
			return temporal.NewNonRetryableApplicationError("vector count does not match items", "BadBatch", nil)
		}
		// An empty tenant would drop the tenant filter in storage (mg.WithTenant
		// skips it): refuse before tenant.Set (HERO-264).
		if in.TenantID == "" {
			return temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
		}
		ctx = tenant.Set(ctx, in.TenantID)
		for i, it := range in.Items {
			id, err := bson.ObjectIDFromHex(it.TaskID)
			if err != nil {
				continue // not a task id: nothing to store
			}
			// Idempotent: Put replaces the task's vector, so a retry is safe.
			if err := p.Put(ctx, id, it.Hash, in.Model, in.Vectors[i]); err != nil {
				return err
			}
		}
		return nil
	}
}
