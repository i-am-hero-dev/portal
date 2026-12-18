// Package mcpserver — resolve_keys.go turns task keys into task IDs for
// depends_on (create_task, update_task).
package mcpserver

import "context"

// resolveKeys looks up each key; an unknown or out-of-area key fails the
// call. nil in, nil out.
func (s *Server) resolveKeys(ctx context.Context, keys []string) ([]string, error) {
	if keys == nil {
		return nil, nil
	}
	ids := make([]string, 0, len(keys))
	for _, key := range keys {
		dep, err := s.cfg.Tasks.GetByKey(ctx, key)
		if err != nil {
			return nil, err
		}
		ids = append(ids, dep.ID.Hex())
	}
	return ids, nil
}
