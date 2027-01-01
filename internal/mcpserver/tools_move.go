// Package mcpserver — tools_move.go applies update_task's parent_key.
package mcpserver

import (
	"context"

	"iamhero.dev/pkg/errx"
)

// parentID resolves update_task's parent_key to the new parent's id ("" =
// detach). Only a lookup: the move itself is checked and stored together with
// the other fields, so a refused field leaves the parent unchanged.
func (s *Server) parentID(ctx context.Context, parentKey string) (string, error) {
	if s.cfg.Mover == nil {
		return "", errx.Validation("moving tasks is not available on this server")
	}
	if parentKey == "" {
		return "", nil
	}
	p, err := s.cfg.Tasks.GetByKey(ctx, parentKey)
	if err != nil {
		return "", err
	}
	return p.ID.Hex(), nil
}
