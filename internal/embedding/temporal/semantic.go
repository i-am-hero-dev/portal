package temporal

import (
	"context"
	"fmt"
	"sort"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/search"
)

// Names of the meaning ranking of a search query.
const (
	SemanticWorkflowName = "embedding.semantic_search"
	RankActivity         = "embedding.rank_query"
	// semanticHits is how many tasks a stored ranking keeps: the fused list
	// is cut to the page's pool anyway.
	semanticHits = 60
	// queryPickup: a person is waiting for the second list, so a query
	// waits only briefly for gpu-box before the CPU takes it.
	queryPickup = 10 * time.Second
)

// SemanticInput is the workflow argument: one query of one tenant. Key is
// embedding.SemanticKey of it, under which the ranking is stored and
// announced.
type SemanticInput struct {
	TenantID string `json:"tenantID"`
	Model    string `json:"model"`
	Query    string `json:"query"`
	Key      string `json:"key"`
}

// RankInput is the Rank activity argument: the query vector to rank by.
type RankInput struct {
	TenantID string    `json:"tenantID"`
	Model    string    `json:"model"`
	Key      string    `json:"key"`
	Vector   []float32 `json:"vector"`
}

// SemanticSearch embeds the query (gpu-box, else the CPU) and ranks the
// tenant's stored task vectors by it. Nothing waits for it: the hub
// answered with keyword hits already and shows these when told.
func SemanticSearch(ctx workflow.Context, in SemanticInput) error {
	rank := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 2 * time.Second},
	})
	vecs, err := EmbedTexts(ctx, in.Model, []string{in.Query})
	if err != nil {
		return fmt.Errorf("embed query: %w", err)
	}
	return workflow.ExecuteActivity(rank, RankActivity,
		RankInput{TenantID: in.TenantID, Model: in.Model, Key: in.Key, Vector: vecs[0]}).Get(rank, nil)
}

// TenantVectors reads one tenant's task vectors (embedding.Store).
type TenantVectors interface {
	ByTenant(ctx context.Context, tenantID, model string) (map[string][]float32, error)
}

// SemanticStore keeps the rankings (embedding.SemanticCache).
type SemanticStore interface {
	Put(ctx context.Context, tenantID, key string, ids []bson.ObjectID) error
}

// Publisher announces a stored ranking to the open pages.
type Publisher interface {
	Publish(ctx context.Context, e *eventmodel.Event) error
}

// RegisterSemantic registers the workflow and the Rank activity on the
// waiter's main queue (it has Mongo and the event bus).
func RegisterSemantic(w worker.Worker, vecs TenantVectors, store SemanticStore, pub Publisher) {
	w.RegisterWorkflowWithOptions(SemanticSearch, workflow.RegisterOptions{Name: SemanticWorkflowName})
	w.RegisterActivityWithOptions(rankQuery(vecs, store, pub), activity.RegisterOptions{Name: RankActivity})
}

// rankQuery is the Rank activity body: cosine of every task vector to the
// query, the close ones kept best first, stored, then announced.
func rankQuery(vecs TenantVectors, store SemanticStore, pub Publisher) func(ctx context.Context, in RankInput) error {
	return func(ctx context.Context, in RankInput) error {
		if in.TenantID == "" || in.Key == "" {
			return temporal.NewNonRetryableApplicationError("missing tenant or key", "BadInput", nil)
		}
		all, err := vecs.ByTenant(ctx, in.TenantID, in.Model)
		if err != nil {
			return err
		}
		ids := closest(in.Vector, all, semanticHits)
		if perr := store.Put(ctx, in.TenantID, in.Key, ids); perr != nil {
			return perr
		}
		e, err := eventmodel.NewEvent(live.SearchReadyTopic, in.TenantID, "semantic-search", map[string]string{"key": in.Key})
		if err != nil {
			return fmt.Errorf("build search-ready event: %w", err)
		}
		// The ranking is stored either way; a lost event only means the
		// open page shows it on the next keystroke.
		if perr := pub.Publish(ctx, e); perr != nil {
			activity.GetLogger(ctx).Warn("publish search-ready", "error", perr.Error())
		}
		return nil
	}
}

// closest returns the ids of up to limit vectors at or above the query
// cosine floor, closest first.
func closest(q []float32, all map[string][]float32, limit int) []bson.ObjectID {
	type scored struct {
		id  bson.ObjectID
		cos float64
	}
	var hits []scored
	for hexID, v := range all {
		c := search.Cosine(q, v)
		if c < search.MinQueryCosine {
			continue
		}
		if id, err := bson.ObjectIDFromHex(hexID); err == nil {
			hits = append(hits, scored{id, c})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].cos > hits[j].cos })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]bson.ObjectID, len(hits))
	for i := range hits {
		out[i] = hits[i].id
	}
	return out
}

// EmbedTexts embeds a few short texts from inside a workflow: the gpu-box
// worker if one picks the activity up within queryPickup, else the
// waiter's CPU worker. It returns one vector per text.
func EmbedTexts(ctx workflow.Context, model string, texts []string) ([][]float32, error) {
	gpu := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue: QueueGPU, ScheduleToStartTimeout: queryPickup, StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	cpu := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue: QueueCPU, StartToCloseTimeout: time.Minute,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 5 * time.Second},
	})
	req := EmbedInput{Model: model, Texts: texts}
	var vecs [][]float32
	if err := workflow.ExecuteActivity(gpu, EmbedActivity, req).Get(gpu, &vecs); err != nil {
		if err = workflow.ExecuteActivity(cpu, EmbedActivity, req).Get(cpu, &vecs); err != nil {
			return nil, err
		}
	}
	if len(vecs) != len(texts) {
		return nil, temporal.NewNonRetryableApplicationError("embedder returned a wrong number of vectors", "BadEmbed", nil)
	}
	return vecs, nil
}
