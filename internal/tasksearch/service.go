package tasksearch

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/search"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

const (
	// MaxQueryRunes bounds the text sent to the ranker, as search_tasks does.
	MaxQueryRunes = 500
	// maxHits keeps the sheet short; a longer list is not a list a person reads.
	maxHits = 20
	// rankPool is how many ranked tasks are fetched before open ones are moved
	// to the front, so open tasks are not crowded out by closed best matches.
	rankPool = 60
)

var (
	// numberRe is a bare task number ("520"), meaning "that number in my project".
	numberRe = regexp.MustCompile(`^[1-9][0-9]{0,6}$`)
)

// Hit is one search result: what a Next actions row shows.
type Hit struct {
	ID         string
	Key        string
	Title      string
	ProjectKey string
	// StatusLabel and StatusDot are the status in words and its dot class.
	StatusLabel, StatusDot string
	// Open is false for done and cancelled tasks (shown dimmed, after open ones).
	Open bool
}

// Outcome is the answer to one query: either a task to open right away
// (Jump, the task id) or a list of hits.
type Outcome struct {
	Jump string
	Hits []Hit
}

// Service answers global search queries.
type Service struct {
	tasks    Tasks
	projects Projects
	embed    Embeddings
}

// New builds the service. embed may be nil (keyword ranking only).
func New(tasks Tasks, projects Projects, embed Embeddings) *Service {
	return &Service{tasks: tasks, projects: projects, embed: embed}
}

// Find resolves a query. A task key, or a bare number inside a focused
// area, that names exactly one visible task sets Jump; everything else lists
// hits, exact key matches first, then words matches with open tasks before
// closed ones.
func (s *Service) Find(ctx context.Context, raw string) (Outcome, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return Outcome{}, nil
	}
	if len([]rune(q)) > MaxQueryRunes {
		return Outcome{}, errx.Validation("search text is longer than 500 characters")
	}
	list, err := s.projects.List(ctx)
	if err != nil {
		return Outcome{}, err
	}
	visible := make(map[string]string, len(list)) // project id -> key
	for _, p := range list {
		visible[p.ID.Hex()] = p.Key
	}

	exact, jump, err := s.exact(ctx, q, list, visible)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{Hits: exact}
	if jump {
		out.Jump = exact[0].ID
		return out, nil
	}
	words, err := s.words(ctx, q, visible)
	if err != nil {
		return Outcome{}, err
	}
	seen := make(map[string]bool, len(exact))
	for _, h := range exact {
		seen[h.ID] = true
	}
	for _, h := range words {
		if !seen[h.ID] && len(out.Hits) < maxHits {
			out.Hits = append(out.Hits, h)
		}
	}
	return out, nil
}

// exact looks the query up as a task key or a bare number. jump is true when
// the answer is one definite task the person should be taken to.
func (s *Service) exact(ctx context.Context, q string, list []*projectmodel.Project, visible map[string]string) (hits []Hit, jump bool, err error) {
	switch {
	case isKey(q):
		t, err := s.byKey(ctx, strings.ToUpper(q), visible)
		if err != nil || t == nil {
			return nil, false, err
		}
		return []Hit{hitOf(t, visible)}, true, nil
	case numberRe.MatchString(q):
		focus := areascope.Focus(ctx)
		for _, p := range focusedKeys(list, focus) {
			t, err := s.byKey(ctx, p+"-"+q, visible)
			if err != nil {
				return nil, false, err
			}
			if t != nil {
				hits = append(hits, hitOf(t, visible))
			}
		}
		// Without a focus a number is ambiguous across projects: list, never jump.
		return hits, focus != "" && len(hits) == 1, nil
	}
	return nil, false, nil
}

// focusedKeys returns the keys of the projects a bare number is looked up
// in: those of the focused area, or every visible project without a focus.
func focusedKeys(list []*projectmodel.Project, focus string) []string {
	var keys []string
	for _, p := range list {
		if focus == "" || areascope.Same(p.Area, focus) {
			keys = append(keys, p.Key)
		}
	}
	return keys
}

// byKey is a scoped key lookup; "not found" is an answer (nil), not an error.
func (s *Service) byKey(ctx context.Context, key string, visible map[string]string) (*taskmodel.Task, error) {
	t, err := s.tasks.GetByKey(ctx, key)
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, ok := visible[t.ProjectID.Hex()]; !ok {
		return nil, nil
	}
	return t, nil
}

// words ranks the visible tasks with the shared ranker, open tasks first.
func (s *Service) words(ctx context.Context, q string, visible map[string]string) ([]Hit, error) {
	all, err := s.tasks.WorkingSet(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	pool := make([]*taskmodel.Task, 0, len(all))
	for _, t := range all {
		if _, ok := visible[t.ProjectID.Hex()]; ok {
			pool = append(pool, t)
		}
	}
	var ranked []search.Hit
	if s.embed != nil {
		ranked = search.Hybrid(q, s.embed.Query(ctx, q), pool, s.embed.Vectors(ctx, pool), rankPool)
	} else {
		ranked = search.Rank(q, pool, rankPool)
	}
	// Open first, each group keeping the ranker's order.
	var open, closed []Hit
	for _, h := range ranked {
		if taskmodel.IsClosed(h.Task.Status) {
			closed = append(closed, hitOf(h.Task, visible))
		} else {
			open = append(open, hitOf(h.Task, visible))
		}
	}
	hits := make([]Hit, 0, len(open)+len(closed))
	hits = append(hits, open...)
	hits = append(hits, closed...)
	if len(hits) > maxHits {
		hits = hits[:maxHits]
	}
	return hits, nil
}

// hitOf is the row data of a task. The status look mirrors the Next actions
// rows (claimed tasks show as "claimed").
func hitOf(t *taskmodel.Task, visible map[string]string) Hit {
	label, dot := taskviews.StatusLook(t, utc.Now())
	return Hit{ID: t.ID.Hex(), Key: t.Key, Title: t.Title, ProjectKey: visible[t.ProjectID.Hex()], StatusLabel: label, StatusDot: dot, Open: !taskmodel.IsClosed(t.Status)}
}

// isKey reports whether a typed query is a task key in any case. The shape
// is pkg/taskkey's, the one every other key check uses.
func isKey(q string) bool {
	_, ok := taskkey.Normalize(q)
	return ok
}
