// Package mcpserver — tools_search.go: search_tasks and the related tasks
// get_task returns (HERO-15). Results are kept small on purpose (the gandalf
// pattern): key, title, status and a short snippet; get_task has the full text.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/search"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const (
	searchDefaultLimit = 10
	searchMaxLimit     = 20 // keeps an agent's context bounded
	relatedLimit       = 5
)

// SearchTasksIn is the search_tasks input.
type SearchTasksIn struct {
	Query       string `json:"query" jsonschema:"words to find in key, title, tags and description; Ukrainian word forms match (пошуку finds пошук)"`
	ProjectKey  string `json:"project_key,omitempty" jsonschema:"only this project, e.g. HERO"`
	IncludeDone bool   `json:"include_done,omitempty" jsonschema:"also search done and cancelled tasks"`
	Limit       int    `json:"limit,omitempty" jsonschema:"max results, default 10, max 20"`
}

// SearchHitView is one search or related result: enough to decide whether to
// open it with get_task, nothing more.
type SearchHitView struct {
	Key        string  `json:"key"`
	ProjectKey string  `json:"project_key"`
	Title      string  `json:"title"`
	Status     string  `json:"status"`
	Score      float64 `json:"score"`
	Snippet    string  `json:"snippet,omitempty"`
}

// SearchTasksOut is the search_tasks result.
type SearchTasksOut struct {
	Query string          `json:"query"`
	Hits  []SearchHitView `json:"hits"`
}

// Embeddings is what search needs from the embedding service (HERO-104).
type Embeddings interface {
	// Vectors returns the task vectors there are now and queues missing ones.
	Vectors(ctx context.Context, tasks []*taskmodel.Task) map[string][]float32
	// Query embeds the search text; nil when no endpoint answered in time.
	Query(ctx context.Context, q string) []float32
}

// WithEmbeddings turns on semantic ranking for search_tasks and related.
// A nil service keeps keyword ranking.
func (s *Server) WithEmbeddings(e Embeddings) *Server {
	s.embed = e
	return s
}

func (s *Server) registerSearchTools() {
	addTool(s.mcp, &mcp.Tool{
		Name:        "search_tasks",
		Description: "Find tasks by words, best match first. Returns key, title, status and a short snippet (max 20 hits); open one with get_task. Open tasks only unless include_done. Example: {\"query\":\"semantic search\",\"project_key\":\"HERO\"}.",
		Annotations: readOnly,
	}, s.searchTasks)
}

func (s *Server) searchTasks(ctx context.Context, _ *mcp.CallToolRequest, in SearchTasksIn) (*mcp.CallToolResult, SearchTasksOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, SearchTasksOut{}, err
	}
	if len([]rune(in.Query)) > 500 {
		return nil, SearchTasksOut{}, errx.Validation("query is longer than 500 characters")
	}
	limit := in.Limit
	if limit <= 0 || limit > searchMaxLimit {
		limit = searchDefaultLimit
	}
	idx, pool, err := s.searchPool(ctx, in.ProjectKey, in.IncludeDone)
	if err != nil {
		return nil, SearchTasksOut{}, err
	}
	var hits []search.Hit
	if s.embed != nil {
		hits = search.Hybrid(in.Query, s.embed.Query(ctx, in.Query), pool, s.embed.Vectors(ctx, pool), limit)
	} else {
		hits = search.Rank(in.Query, pool, limit)
	}
	return nil, SearchTasksOut{Query: in.Query, Hits: hitViews(hits, idx, true)}, nil
}

// related lists the tasks most related to t across every project the caller
// can see. A failure only drops the list: get_task must still answer.
func (s *Server) related(ctx context.Context, t *taskmodel.Task) []SearchHitView {
	idx, pool, err := s.searchPool(ctx, "", true)
	if err != nil {
		return nil
	}
	if s.embed != nil {
		return hitViews(search.RelatedHybrid(t, pool, s.embed.Vectors(ctx, pool), relatedLimit), idx, false)
	}
	return hitViews(search.Related(t, pool, relatedLimit), idx, false)
}

// searchPool loads open tasks, subtasks included, plus closed ones when
// includeDone (zero doneSince = closed at any time). Only tasks of projects the
// caller can see are kept, so token-area scoping applies as in list_tasks.
func (s *Server) searchPool(ctx context.Context, projectKey string, includeDone bool) (projectIndex, []*taskmodel.Task, error) {
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, nil, err
	}
	only := ""
	if projectKey != "" {
		p := idx.byKey(projectKey)
		if p == nil {
			return nil, nil, errx.NotFound("project not found: " + projectKey)
		}
		only = p.ID.Hex()
	}
	since := utc.Now() // open tasks only
	if includeDone {
		since = time.Time{}
	}
	tasks, err := s.cfg.Tasks.WorkingSet(ctx, since)
	if err != nil {
		return nil, nil, err
	}
	pool := make([]*taskmodel.Task, 0, len(tasks))
	for _, t := range tasks {
		pid := t.ProjectID.Hex()
		if idx[pid] == nil || (only != "" && pid != only) {
			continue
		}
		if !includeDone && taskmodel.IsClosed(t.Status) {
			continue
		}
		pool = append(pool, t)
	}
	return idx, pool, nil
}

func hitViews(hits []search.Hit, idx projectIndex, withSnippet bool) []SearchHitView {
	out := make([]SearchHitView, 0, len(hits))
	for _, h := range hits {
		v := SearchHitView{Key: h.Task.Key, Title: h.Task.Title, Status: h.Task.Status, Score: h.Score}
		if p := idx[h.Task.ProjectID.Hex()]; p != nil {
			v.ProjectKey = p.Key
		}
		if withSnippet {
			v.Snippet = h.Snippet
		}
		out = append(out, v)
	}
	return out
}
