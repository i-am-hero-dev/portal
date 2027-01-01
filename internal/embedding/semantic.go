package embedding

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	embedtemporal "iamhero.dev/internal/embedding/temporal"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// startWait bounds the start of a ranking. The start runs beside the
// request, which answers with the word hits and the pending key at once:
// a Temporal round trip measured 0.3 s on prod, over the 80 ms budget.
const startWait = 3 * time.Second

// TaskLoader reads tasks by id in the caller's scope, in the given order.
type TaskLoader interface {
	ByIDs(ctx context.Context, ids []bson.ObjectID) ([]*taskmodel.Task, error)
}

// Semantic answers the meaning part of a search from stored rankings only.
// A request never embeds: on a miss it starts the SemanticSearch workflow,
// which ranks in the waiter, stores the result and tells the page.
type Semantic struct {
	cache *SemanticCache
	tasks TaskLoader
	tc    client.Client
	queue string
	model string
	log   *zap.Logger
}

// NewSemantic wires the cache, the task loader and the workflow starter.
func NewSemantic(cache *SemanticCache, tasks TaskLoader, tc client.Client, queue, model string, log *zap.Logger) *Semantic {
	return &Semantic{cache: cache, tasks: tasks, tc: tc, queue: queue, model: model, log: log}
}

// Lookup returns the tasks ranked by meaning for q, best first, with ready
// true when a stored ranking exists. Otherwise pending is the key the
// page waits for (a live "search-ready" event) while the workflow runs.
func (s *Semantic) Lookup(ctx context.Context, q string) (tasks []*taskmodel.Task, ready bool, pending string) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return nil, false, ""
	}
	key := SemanticKey(tid, s.model, q)
	ids, ok, err := s.cache.Get(ctx, tid, key)
	if err != nil {
		logctx.L(ctx, s.log).Warn("read semantic result, keywords only", zap.Error(err))
		return nil, false, ""
	}
	if ok {
		got, lerr := s.tasks.ByIDs(ctx, ids)
		if lerr != nil {
			logctx.L(ctx, s.log).Warn("load semantic hits, keywords only", zap.Error(lerr))
			return nil, false, ""
		}
		return got, true, ""
	}
	// The start outlives the request: q may point into the request's buffer,
	// which the next request overwrites, so the goroutine gets a copy.
	go s.start(logctx.Detach(ctx), strings.Clone(tid), key, strings.Clone(q))
	return nil, false, key
}

// start asks Temporal to rank q; a ranking of the same query already
// running is reused (one workflow per key), never doubled per keystroke.
func (s *Semantic) start(ctx context.Context, tid, key, q string) {
	sctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	_, err := s.tc.ExecuteWorkflow(sctx, client.StartWorkflowOptions{
		ID:                       "search-" + key,
		TaskQueue:                s.queue,
		WorkflowExecutionTimeout: 2 * time.Minute,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, embedtemporal.SemanticWorkflowName, embedtemporal.SemanticInput{TenantID: tid, Model: s.model, Query: q, Key: key})
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if err != nil && !errors.As(err, &started) {
		// The page keeps its word hits; the next search of the same words
		// tries again.
		logctx.L(ctx, s.log).Warn("start semantic search, keywords only", zap.Error(err))
	}
}
