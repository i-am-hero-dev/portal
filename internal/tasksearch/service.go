package tasksearch

import (
	"context"
	"errors"
	"regexp"
	"strings"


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
	// Pending is set while the meaning ranking of the query is made in the
	// background: the key of the live "search-ready" event that tells the
	// page to fetch the results again.
	Pending string
}

// Service answers global search queries.
type Service struct {
	tasks    Tasks
	projects Projects
	semantic Semantic
}

// New builds the service. semantic may be nil (keyword ranking only).
func New(tasks Tasks, projects Projects, semantic Semantic) *Service {
	return &Service{tasks: tasks, projects: projects, semantic: semantic}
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
	words, pending, err := s.words(ctx, q, visible)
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
	out.Pending = pending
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
		projects := focusedKeys(list, focus)
		keys := make([]string, len(projects))
		for i, p := range projects {
			keys[i] = p + "-" + q
		}
		// One query for every project's task with this number.
		found, err := s.tasks.ByKeys(ctx, keys)
		if err != nil {
			return nil, false, err
		}
		byKey := make(map[string]*taskmodel.Task, len(found))
		for _, t := range found {
			byKey[t.Key] = t
		}
		for _, k := range keys { // in project order, as before
			if t := byKey[k]; t != nil {
				if _, ok := visible[t.ProjectID.Hex()]; ok {
					hits = append(hits, hitOf(t, visible))
				}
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

// words ranks the candidate tasks with the shared ranker, fuses in the
// stored meaning ranking when there is one, open tasks first. Nothing here
// waits for an embedding: a missing meaning ranking is made in the
// background and the page is told when it is ready.
func (s *Service) words(ctx context.Context, q string, visible map[string]string) (hits []Hit, pending string, err error) {
	cands, err := s.tasks.Candidates(ctx, q)
	if err != nil {
		return nil, "", err
	}
	ranked := search.Rank(q, onlyVisible(cands, visible), rankPool)
	if meaning, _ := search.SplitStatus(q); s.semantic != nil && meaning != "" {
		byMeaning, ready, key := s.semantic.Lookup(ctx, meaning)
		if ready {
			ranked = search.FuseMeaning(q, ranked, onlyVisible(byMeaning, visible), rankPool)
		}
		pending = key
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
	hits = make([]Hit, 0, len(open)+len(closed))
	hits = append(hits, open...)
	hits = append(hits, closed...)
	if len(hits) > maxHits {
		hits = hits[:maxHits]
	}
	return hits, pending, nil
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

// onlyVisible keeps the tasks of projects the caller can see.
func onlyVisible(tasks []*taskmodel.Task, visible map[string]string) []*taskmodel.Task {
	out := make([]*taskmodel.Task, 0, len(tasks))
	for _, t := range tasks {
		if _, ok := visible[t.ProjectID.Hex()]; ok {
			out = append(out, t)
		}
	}
	return out
}
