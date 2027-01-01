// Package mcpserver — tools_search.go: search_tasks and the related tasks
// get_task returns (HERO-15). Results are kept small on purpose:
// key, title, status and a short snippet; get_task has the full text.
package mcpserver

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/search"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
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
	// Semantic is "pending" while the matches by meaning are being ranked
	// in the background: calling again in a few seconds adds them.
	Semantic string `json:"semantic,omitempty"`
}

// Embeddings is what related tasks need from the embedding service: the
// related lists the waiter ranked and stored (no embedding call, no load of
// every task).
type Embeddings interface {
	// Related returns the stored related tasks of a task, best first, and
	// true when its list was ranked.
	Related(ctx context.Context, taskID bson.ObjectID) (ids []bson.ObjectID, scores []float64, ok bool, err error)
}

// Semantic gives the meaning part of search_tasks from stored rankings
// (embedding.Semantic); a miss starts the background ranking.
type Semantic interface {
	Lookup(ctx context.Context, q string) (tasks []*taskmodel.Task, ready bool, pending string)
}

// WithEmbeddings turns on meaning ranking for related tasks. A nil service
// keeps keyword ranking.
func (s *Server) WithEmbeddings(e Embeddings) *Server {
	s.embed = e
	return s
}

// WithSemantic turns on stored meaning rankings for search_tasks.
func (s *Server) WithSemantic(sem Semantic) *Server {
	s.semantic = sem
	return s
}

func (s *Server) registerSearchTools() {
	addTool(s.mcp, &mcp.Tool{
		Name:        "search_tasks",
		Description: "Find tasks by words, best match first. Returns key, title, status and a short snippet (max 20 hits); open one with get_task. Open tasks only unless include_done. Matches by meaning are ranked in the background: semantic \"pending\" means calling again in a few seconds adds them. Example: {\"query\":\"semantic search\",\"project_key\":\"HERO\"}.",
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
	idx, pool, err := s.searchCandidates(ctx, in)
	if err != nil {
		return nil, SearchTasksOut{}, err
	}
	out := SearchTasksOut{Query: in.Query}
	hits := search.Rank(in.Query, pool, limit)
	if words, _ := search.SplitStatus(in.Query); s.semantic != nil && words != "" {
		byMeaning, ready, pending := s.semantic.Lookup(ctx, words)
		if ready {
			hits = search.FuseMeaning(in.Query, hits, s.keep(idx, byMeaning, in), limit)
		} else if pending != "" {
			out.Semantic = "pending"
		}
	}
	out.Hits = hitViews(hits, idx, true)
	return nil, out, nil
}

// related lists the tasks most related to t across every project the caller
// can see: the stored list when the waiter ranked one, otherwise a keyword
// ranking over the tasks sharing t's words (one indexed query). Never a load
// of every task. A failure only drops the list: get_task must still answer.
func (s *Server) related(ctx context.Context, t *taskmodel.Task, idx projectIndex) []SearchHitView {
	if s.embed != nil && s.cfg.SearchQueries != nil {
		if hits, ok := s.storedRelated(ctx, t, idx); ok {
			return hitViews(hits, idx, false)
		}
	}
	if s.cfg.SearchQueries == nil {
		return nil
	}
	pool, err := s.cfg.SearchQueries.Candidates(ctx, search.RelatedQuery(t))
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("related tasks left out", zap.String("task", t.Key), zap.Error(err))
		return nil
	}
	return hitViews(search.Related(t, s.keep(idx, pool, SearchTasksIn{IncludeDone: true}), relatedLimit), idx, false)
}

// storedRelated reads t's ranked list and the tasks on it, keeping those
// the caller can see; false when there is no list yet.
func (s *Server) storedRelated(ctx context.Context, t *taskmodel.Task, idx projectIndex) ([]search.Hit, bool) {
	ids, scores, ok, err := s.embed.Related(ctx, t.ID)
	if err != nil || !ok {
		return nil, false
	}
	tasks, err := s.cfg.SearchQueries.ByIDs(ctx, ids)
	if err != nil {
		return nil, false
	}
	score := make(map[bson.ObjectID]float64, len(ids))
	for i, id := range ids {
		if i < len(scores) {
			score[id] = scores[i]
		}
	}
	var hits []search.Hit
	for _, o := range s.keep(idx, tasks, SearchTasksIn{IncludeDone: true}) {
		if len(hits) == relatedLimit {
			break
		}
		hits = append(hits, search.Hit{Task: o, Score: score[o.ID]})
	}
	return hits, true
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
