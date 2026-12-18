// Package temporal runs task embedding on Temporal (HERO-104). Every async job
// in iamhero goes through Temporal, so the hub only starts a workflow and the
// vectors are computed by whichever worker has a model:
//
//   - first the gpu-box worker (task queue QueueGPU, cmd/embed-worker on gpu-box);
//   - if no gpu-box worker picks the batch up within gpuPickup (gpu-box down or
//     busy), the same activity runs on QueueCPU, polled by the waiter on prod
//     with the local CPU Ollama, and retries there until it succeeds.
//
// The gpu-box worker only turns text into numbers: it needs no Mongo and no app
// secrets. Storing the vectors is a separate activity on the waiter's queue.
package temporal

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// Names and task queues shared by the hub, the waiter and the gpu-box worker.
const (
	WorkflowName  = "embedding.embed_tasks"
	EmbedActivity = "embedding.embed"
	StoreActivity = "embedding.store"
	QueueGPU      = "iamhero-embed-gpu"
	QueueCPU      = "iamhero-embed-cpu"
)

const (
	// gpuPickup is how long a batch waits for a gpu-box worker before the CPU
	// takes it (ScheduleToStart: Temporal fails the attempt if nobody polls).
	gpuPickup = time.Minute
	// batchSize keeps one activity call short and its result small in history
	// (16 × 1024 floats ≈ 150 KB).
	batchSize = 16
)

// Item is one task to embed.
type Item struct {
	TaskID string `json:"taskID"`
	Hash   string `json:"hash"` // embedding.TextHash of Text + model
	Text   string `json:"text"`
}

// Input is the workflow argument: one tenant's tasks with missing or stale
// vectors.
type Input struct {
	TenantID string `json:"tenantID"`
	Model    string `json:"model"`
	Items    []Item `json:"items"`
}

// EmbedInput is the Embed activity argument.
type EmbedInput struct {
	Model string   `json:"model"`
	Texts []string `json:"texts"`
}

// StoreInput is the Store activity argument.
type StoreInput struct {
	TenantID string      `json:"tenantID"`
	Model    string      `json:"model"`
	Items    []Item      `json:"items"` // Text is dropped before storing
	Vectors  [][]float32 `json:"vectors"`
}

// EmbedTasks embeds the items batch by batch: gpu-box first, CPU otherwise, then
// stores each batch. A batch that fails on both waits and retries on the CPU
// queue (unlimited attempts, backoff up to 5 min), which is the "queue waits
// for a model" the owner asked for.
func EmbedTasks(ctx workflow.Context, in Input) error {
	gpu := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue:              QueueGPU,
		ScheduleToStartTimeout: gpuPickup,
		StartToCloseTimeout:    2 * time.Minute,
		RetryPolicy:            &temporal.RetryPolicy{MaximumAttempts: 1}, // a failure goes to the CPU, not back to gpu-box
	})
	cpu := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue:           QueueCPU,
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 30 * time.Second, BackoffCoefficient: 2, MaximumInterval: 5 * time.Minute},
	})
	store := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second},
	})
	log := workflow.GetLogger(ctx)
	for start := 0; start < len(in.Items); start += batchSize {
		batch := in.Items[start:min(start+batchSize, len(in.Items))]
		req := EmbedInput{Model: in.Model, Texts: make([]string, len(batch))}
		for i, it := range batch {
			req.Texts[i] = it.Text
		}
		var vecs [][]float32
		if err := workflow.ExecuteActivity(gpu, EmbedActivity, req).Get(gpu, &vecs); err != nil {
			log.Info("gpu-box did not embed the batch, using the CPU", "error", err.Error())
			if err = workflow.ExecuteActivity(cpu, EmbedActivity, req).Get(cpu, &vecs); err != nil {
				return fmt.Errorf("embed batch at %d: %w", start, err)
			}
		}
		items := make([]Item, len(batch))
		for i, it := range batch {
			items[i] = Item{TaskID: it.TaskID, Hash: it.Hash}
		}
		if err := workflow.ExecuteActivity(store, StoreActivity, StoreInput{TenantID: in.TenantID, Model: in.Model, Items: items, Vectors: vecs}).Get(store, nil); err != nil {
			return fmt.Errorf("store batch at %d: %w", start, err)
		}
	}
	return nil
}
