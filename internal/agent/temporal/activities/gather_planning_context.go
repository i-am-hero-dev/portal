// Package activities — gather_planning_context.go implements the first activity
// in the planning pipeline. It queries the KG for code symbols, existing tasks,
// and project metadata to build a PlanningContext for the LLM analysis.
package activities

import (
	"context"
	"strings"
	"sync"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// GatherPlanningContextActivityName is the registered Temporal activity name.
const GatherPlanningContextActivityName = "agent.gather-planning-context"

// queryTimeout is the per-query timeout for individual DB queries.
const queryTimeout = 10 * time.Second

// heartbeatInterval must be well under the workflow's 5s HeartbeatTimeout
// for this activity, otherwise a single delayed tick fails the attempt.
const heartbeatInterval = 2 * time.Second

// GatherPlanningContextInput holds the parameters for context gathering.
type GatherPlanningContextInput struct {
	TenantID  string `json:"tenantID"`
	ProjectID string `json:"projectID"`
	TaskID    string `json:"taskID"`
}

// GatherPlanningContextOutput holds the gathered context and timing metadata.
type GatherPlanningContextOutput struct {
	Context          model.PlanningContext `json:"context"`
	GatherDurationMs int64                 `json:"gatherDurationMs"`
}

// gatherPlanningContext fetches task details, code symbols, existing tasks,
// and project metadata in parallel. The target task fetch is required; all
// other queries use partial failure tolerance (logged at Warn, not Error).
func (a *PlanningActivities) gatherPlanningContext(
	ctx context.Context, input GatherPlanningContextInput,
) (*GatherPlanningContextOutput, error) {
	// Activities run outside any HTTP request, so the tenant the storage layer
	// filters by must be put into the context from the workflow input.
	// An empty tenant would drop the tenant filter in storage: refuse before
	// tenant.Set (HERO-264).
	if input.TenantID == "" {
		return nil, temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	ctx = tenant.Set(ctx, input.TenantID)
	start := utc.Now()
	result := &model.PlanningContext{}
	var mu sync.Mutex

	// 1. Fetch target task — REQUIRED.
	t, err := a.taskSvc.GetByID(ctx, input.TaskID)
	if err != nil {
		return nil, err // fail if task not found
	}
	result.Task = model.TaskSummary{
		ID:          t.ID.Hex(),
		Key:         t.Key,
		Title:       t.Title,
		Description: t.Description,
		Status:      t.Status,
		Priority:    t.Priority,
	}

	// 2-4. Optional queries in parallel with heartbeat.
	eg, egCtx := errgroup.WithContext(ctx)

	// Code symbols from KG.
	eg.Go(func() error {
		a.gatherCodeSymbols(egCtx, input, t.Title, t.Description, &mu, result)
		return nil // never return error — partial context is acceptable
	})

	// Existing tasks in project for cross-task awareness.
	eg.Go(func() error {
		a.gatherExistingTasks(egCtx, input.ProjectID, &mu, result)
		return nil
	})

	// Project metadata.
	eg.Go(func() error {
		a.gatherProjectMeta(egCtx, input.ProjectID, &mu, result)
		return nil
	})

	// Heartbeat while the queries run. It must live outside the errgroup:
	// egCtx is only cancelled after eg.Wait() returns, so a heartbeat loop
	// inside the group would keep Wait() blocked until Temporal killed the
	// activity on its heartbeat timeout.
	stopHeartbeat := make(chan struct{})
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopHeartbeat:
				return
			case <-ticker.C:
				activity.RecordHeartbeat(ctx, "gathering context")
			}
		}
	}()

	// All goroutines return nil (partial failure tolerance), so eg.Wait()
	// always returns nil. Log at debug level if it ever changes.
	err = eg.Wait()
	close(stopHeartbeat)
	if err != nil {
		logctx.L(ctx, a.log).Debug("errgroup returned unexpected error during context gathering", zap.Error(err))
	}

	duration := utc.Now().Sub(start)
	logctx.L(ctx, a.log).Info("planning context gathered",
		zap.String("taskID", input.TaskID),
		zap.Int("codeSymbols", len(result.CodeSymbols)),
		zap.Int("existingTasks", len(result.ExistingTasks)),
		zap.Duration("duration", duration),
	)

	return &GatherPlanningContextOutput{
		Context:          *result,
		GatherDurationMs: duration.Milliseconds(),
	}, nil
}

// gatherCodeSymbols queries the KG for code symbols matching task keywords.
func (a *PlanningActivities) gatherCodeSymbols(
	ctx context.Context, input GatherPlanningContextInput,
	title, description string, mu *sync.Mutex, result *model.PlanningContext,
) {
	if a.codeSymbolQuerier == nil {
		return
	}

	qCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	keywords := extractKeywords(title, description)
	if len(keywords) == 0 {
		return
	}

	refs, err := a.codeSymbolQuerier.FindByKeywords(qCtx, input.TenantID, input.ProjectID, keywords)
	if err != nil {
		logctx.L(ctx, a.log).Warn("gather code symbols failed", zap.Error(err))
		return
	}

	mu.Lock()
	result.CodeSymbols = refs
	mu.Unlock()
}

// gatherExistingTasks fetches sibling tasks in the project.
func (a *PlanningActivities) gatherExistingTasks(
	ctx context.Context, projectID string, mu *sync.Mutex, result *model.PlanningContext,
) {
	qCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	tasks, err := a.taskSvc.List(qCtx, projectID)
	if err != nil {
		logctx.L(ctx, a.log).Warn("gather existing tasks failed", zap.Error(err))
		return
	}

	summaries := make([]model.TaskSummary, 0, len(tasks))
	for _, t := range tasks {
		summaries = append(summaries, model.TaskSummary{
			ID:       t.ID.Hex(),
			Key:      t.Key,
			Title:    t.Title,
			Status:   t.Status,
			Priority: t.Priority,
		})
	}

	mu.Lock()
	result.ExistingTasks = summaries
	mu.Unlock()
}

// gatherProjectMeta fetches project-level metadata.
func (a *PlanningActivities) gatherProjectMeta(
	ctx context.Context, projectID string, mu *sync.Mutex, result *model.PlanningContext,
) {
	if a.projSvc == nil {
		return
	}

	qCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	proj, err := a.projSvc.GetByID(qCtx, projectID)
	if err != nil {
		logctx.L(ctx, a.log).Warn("gather project meta failed", zap.Error(err))
		return
	}

	mu.Lock()
	result.ProjectMeta = model.ProjectMetaSummary{
		Name:        proj.Name,
		Description: proj.Description,
	}
	mu.Unlock()
}

// extractKeywords splits title and description into meaningful search terms.
// Filters out common stop words and short tokens.
func extractKeywords(title, description string) []string {
	combined := title + " " + description
	words := strings.Fields(combined)

	stopWords := map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true,
		"is": true, "in": true, "to": true, "for": true, "of": true,
		"on": true, "at": true, "by": true, "with": true, "from": true,
		"as": true, "it": true, "be": true, "this": true, "that": true,
		"i": true, "we": true, "so": true, "can": true, "do": true,
	}

	seen := make(map[string]bool)
	var keywords []string
	for _, w := range words {
		lower := strings.ToLower(w)
		if len(lower) < 3 || stopWords[lower] || seen[lower] {
			continue
		}
		seen[lower] = true
		keywords = append(keywords, lower)
		if len(keywords) >= 10 {
			break // cap keyword count for query efficiency
		}
	}
	return keywords
}
