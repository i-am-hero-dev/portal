package mcpserver

import (
	"context"

	"iamhero.dev/pkg/errx"

	taskmodel "iamhero.dev/internal/task/model"
)

// searchCandidates reads the tasks search_tasks ranks: those sharing a word
// with the query (stored search words, one indexed query), kept to the
// projects the caller can see, the asked project and open tasks unless
// include_done. Without SearchQueries it falls back to the working set.
func (s *Server) searchCandidates(ctx context.Context, in SearchTasksIn) (projectIndex, []*taskmodel.Task, error) {
	if s.cfg.SearchQueries == nil {
		return s.searchPool(ctx, in.ProjectKey, in.IncludeDone)
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, nil, err
	}
	if in.ProjectKey != "" && idx.byKey(in.ProjectKey) == nil {
		return nil, nil, errx.NotFound("project not found: " + in.ProjectKey)
	}
	cands, err := s.cfg.SearchQueries.Candidates(ctx, in.Query)
	if err != nil {
		return nil, nil, err
	}
	return idx, s.keep(idx, cands, in), nil
}

// keep filters tasks to what the search asked for and the caller may see.
func (s *Server) keep(idx projectIndex, tasks []*taskmodel.Task, in SearchTasksIn) []*taskmodel.Task {
	only := ""
	if in.ProjectKey != "" {
		if p := idx.byKey(in.ProjectKey); p != nil {
			only = p.ID.Hex()
		}
	}
	out := make([]*taskmodel.Task, 0, len(tasks))
	for _, t := range tasks {
		pid := t.ProjectID.Hex()
		if idx[pid] == nil || (only != "" && pid != only) {
			continue
		}
		if !in.IncludeDone && taskmodel.IsClosed(t.Status) {
			continue
		}
		out = append(out, t)
	}
	return out
}
