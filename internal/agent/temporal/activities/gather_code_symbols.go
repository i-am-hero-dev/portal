// Package activities — gather_code_symbols.go declares the optional source of
// code symbols for planning context. The Neo4j-backed implementation was removed
// together with the knowledge graph; the interface stays so a future source
// (e.g. a repo index) can plug in without touching the planning activities.
package activities

import (
	"context"

	"iamhero.dev/internal/agent/model"
)

// CodeSymbolQuerier finds code symbols matching task keywords. Optional —
// when nil, planning runs without a code-symbol section in the prompt.
type CodeSymbolQuerier interface {
	FindByKeywords(ctx context.Context, tenantID, projectID string, keywords []string) ([]model.CodeSymbolRef, error)
}
