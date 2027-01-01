package mcpserver

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// maxTaskKeys bounds task_keys of list_tasks.
const maxTaskKeys = 100

// creatorUnknown finds the tasks from before the creator was stored.
const creatorUnknown = actor.DisplayUnknown

// createdFilter is created_by, created_after and created_before of list_tasks.
type createdFilter struct {
	by            string                 // lower case; "" = anybody
	session       *eventmodel.SessionRow // set when by is the id of a known session
	after, before time.Time              // zero = open
}

// createdFilter reads the created_ fields; nil when none was given.
func (s *Server) createdFilter(ctx context.Context, in *ListTasksIn) (*createdFilter, error) {
	by := strings.TrimSpace(in.CreatedBy)
	if by == "" && in.CreatedAfter == "" && in.CreatedBefore == "" {
		return nil, nil //nolint:nilnil // no filter is an answer
	}
	f := &createdFilter{by: strings.ToLower(by)}
	var err error
	if f.after, err = timeField("created_after", in.CreatedAfter); err != nil {
		return nil, err
	}
	if f.before, err = timeField("created_before", in.CreatedBefore); err != nil {
		return nil, err
	}
	if by == "" || f.by == creatorUnknown || actor.Type(f.by).IsValid() || len(by) > maxSessionIDLen {
		return f, nil
	}
	sid, known, err := s.ownSession(ctx, by) // also finds the bare id of a Codex or Pi session
	if err != nil {
		return nil, err
	}
	if known {
		f.session, err = s.knownSession(ctx, sid)
	}
	return f, err
}

// timeField parses a day (midnight UTC) or an RFC3339 time; zero for "".
func timeField(name, raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.DateOnly, time.RFC3339} {
		if at, err := time.Parse(layout, raw); err == nil {
			return at.UTC(), nil
		}
	}
	return time.Time{}, errx.Validation(name + " must be YYYY-MM-DD or an RFC3339 time, e.g. 2026-12-24T10:00:00Z")
}

// has reports whether the task passes; a nil filter passes everything.
func (f *createdFilter) has(t *taskmodel.Task) bool {
	if f == nil {
		return true
	}
	if t.CreatedAt.Before(f.after) || (!f.before.IsZero() && !t.CreatedAt.Before(f.before)) {
		return false
	}
	c := t.CreatedBy
	switch {
	case f.by == "":
		return true
	case c == nil:
		return f.by == creatorUnknown
	case f.session != nil:
		return f.session.Holds(c.ID)
	case actor.Type(f.by).IsValid():
		return c.Type == f.by
	}
	return strings.Contains(strings.ToLower(c.By()), f.by)
}

func checkTaskKeys(in *ListTasksIn) error {
	switch {
	case len(in.TaskKeys) > maxTaskKeys:
		return errx.Validation("at most 100 task_keys in one call")
	case len(in.TaskKeys) > 0 && in.View != "":
		return errx.Validation("task_keys does not go with view: leave view out")
	case in.WithDependencies && len(in.TaskKeys) == 0:
		return errx.Validation("with_dependencies needs task_keys: the tasks to start from")
	}
	return nil
}

// namedAlone are the task_keys as stored, when no other task has to be read for
// the answer. The way to a dependency can go through any task, so with
// dependencies the list reads the whole project.
func namedAlone(in *ListTasksIn) []string {
	if in.WithDependencies {
		return nil
	}
	refs := make([]string, 0, len(in.TaskKeys))
	for _, name := range in.TaskKeys {
		refs = append(refs, strings.ToUpper(task.CleanRef(name)))
	}
	return refs
}

// pickTasks keeps the named tasks of all, in the order of all, and with deps
// everything they depend on. missing are the names that fit no task.
func pickTasks(all []*taskmodel.Task, names []string, deps bool) (picked []*taskmodel.Task, missing []string) {
	byRef := make(map[string]*taskmodel.Task, 2*len(all))
	for _, t := range all {
		byRef[strings.ToUpper(t.Key)], byRef[strings.ToUpper(t.ID.Hex())] = t, t
	}
	keep := map[bson.ObjectID]bool{}
	var next []*taskmodel.Task
	for _, name := range names {
		if t := byRef[strings.ToUpper(task.CleanRef(name))]; t != nil {
			next = append(next, t)
		} else {
			missing = append(missing, name)
		}
	}
	for len(next) > 0 {
		t := next[len(next)-1]
		next = next[:len(next)-1]
		if keep[t.ID] {
			continue
		}
		keep[t.ID] = true
		if !deps {
			continue
		}
		for _, id := range t.DependsOn {
			if d := byRef[strings.ToUpper(id.Hex())]; d != nil {
				next = append(next, d)
			}
		}
	}
	for _, t := range all {
		if keep[t.ID] {
			picked = append(picked, t)
		}
	}
	return picked, slices.Compact(missing)
}

// notFollowed are the keys of dependencies that are not among the picked tasks.
func notFollowed(picked []*taskmodel.Task, keys map[bson.ObjectID]string) []string {
	have := make(map[bson.ObjectID]bool, len(picked))
	for _, t := range picked {
		have[t.ID] = true
	}
	var out []string
	for _, t := range picked {
		for _, id := range t.DependsOn {
			if key := keys[id]; key != "" && !have[id] {
				have[id] = true
				out = append(out, key)
			}
		}
	}
	return out
}

// setLinkKeys names the parent and the dependencies of a listed task by key. One
// that was deleted or that the caller may not see has no key and is left out, as
// in get_task.
func setLinkKeys(v *TaskView, t *taskmodel.Task, keys map[bson.ObjectID]string) {
	if t.ParentTaskID != nil {
		v.ParentKey = keys[*t.ParentTaskID]
	}
	for _, id := range t.DependsOn {
		if key := keys[id]; key != "" {
			v.DependsOn = append(v.DependsOn, key)
		}
	}
}

// setCreated says who created the task and when.
func setCreated(v *TaskView, t *taskmodel.Task) {
	v.CollectsFindings = t.CollectsFindings()
	v.CreatedAt, v.CreatedBy = t.CreatedAt.UTC().Format(time.RFC3339), t.CreatedBy.By()
	if t.CreatedBy != nil {
		v.CreatedByType = t.CreatedBy.Type
	}
}
