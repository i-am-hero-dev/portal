// Package mcpserver — tools_contexts.go: the context registry for agents
// (HERO-319). Agents may not invent contexts in set_tag; they list the
// existing ones ranked by their words and create a new one only with a
// description that does not copy an existing context; the comparison by
// meaning runs in the background (contextreview).
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const (
	contextsDefaultLimit = 20
	contextsMaxLimit     = 100
)

// ListContextsIn is the list_contexts input.
type ListContextsIn struct {
	Query string `json:"query,omitempty" jsonschema:"what the task needs, e.g. its title; contexts sharing its words come first. Empty: all, by name"`
	Limit int    `json:"limit,omitempty" jsonschema:"max contexts, default 20, max 100"`
}

// ContextView is one context for an agent.
type ContextView struct {
	Name             string  `json:"name"`
	Description      string  `json:"description,omitempty"`
	NeedsDescription bool    `json:"needs_description,omitempty"`
	Score            float64 `json:"score,omitempty"`
}

// ListContextsOut is the list_contexts result.
type ListContextsOut struct {
	Contexts []ContextView `json:"contexts"`
	Total    int           `json:"total"`
}

// CreateContextIn is the create_context input.
type CreateContextIn struct {
	Name        string `json:"name" jsonschema:"the tag, lowercase, e.g. computer or errands/hardware"`
	Description string `json:"description" jsonschema:"10..500 characters: where or with what tasks with this context are done"`
}

// CreateContextOut is the create_context result.
type CreateContextOut struct {
	Context ContextView `json:"context"`
	// Unchecked: not yet compared with the others by meaning; the check runs
	// in the background and files an inbox item for the owner if it finds a
	// context that means the same.
	Unchecked bool `json:"unchecked,omitempty"`
}

// WithContexts offers list_contexts and create_context. Called before
// tools are listed by clients; nil keeps them off.
func (s *Server) WithContexts(c *contexts.Service) *Server {
	if c == nil {
		return s
	}
	addTool(s.mcp, &mcp.Tool{
		Name:        "list_contexts",
		Description: "List GTD contexts (plain tags such as computer, home, errands) with their descriptions. Pass the task title as query to get the most fitting first. set_tag accepts only an existing context; pick from here before creating one. Example: {\"query\":\"replace the GPU fan\"}.",
		Annotations: readOnly,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListContextsIn) (*mcp.CallToolResult, ListContextsOut, error) {
		return listContexts(ctx, c, in)
	})
	addTool(s.mcp, &mcp.Tool{
		Name:        "create_context",
		Description: "Create a GTD context only when list_contexts has none that fits. The description says where or with what such tasks are done; it is refused at once when its words nearly copy an existing context, and the refusal names it; one meaning the same in other words is found in the background; the owner decides on a merge. A context with needs_description gets its description this way. Example: {\"name\":\"phone\",\"description\":\"calls and things done on the phone, away from a computer\"}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in CreateContextIn) (*mcp.CallToolResult, CreateContextOut, error) {
		if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
			return nil, CreateContextOut{}, err
		}
		got, err := c.Create(ctx, in.Name, in.Description)
		if err != nil {
			return nil, CreateContextOut{}, err
		}
		return nil, CreateContextOut{Context: ContextView{Name: got.Name, Description: got.Description}, Unchecked: got.Unchecked}, nil
	})
	addTool(s.mcp, &mcp.Tool{
		Name:        "merge_contexts",
		Description: "Fold one context into another: every task tagged from gets into instead, and from is deleted. Use it for two contexts that mean the same place or tool. Example: {\"from\":\"disk\",\"into\":\"computer\"}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in MergeContextsIn) (*mcp.CallToolResult, MergeContextsOut, error) {
		if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
			return nil, MergeContextsOut{}, err
		}
		n, err := c.Merge(ctx, tenant.MustGet(ctx), in.From, in.Into)
		if err != nil {
			return nil, MergeContextsOut{}, err
		}
		return nil, MergeContextsOut{Retagged: n}, nil
	})
	return s
}

// MergeContextsIn is the merge_contexts input.
type MergeContextsIn struct {
	From string `json:"from" jsonschema:"the context that goes away"`
	Into string `json:"into" jsonschema:"the context its tasks get instead; must exist"`
}

// MergeContextsOut is the merge_contexts result.
type MergeContextsOut struct {
	Retagged int64 `json:"retagged"` // tasks that carried from
}

func listContexts(ctx context.Context, c *contexts.Service, in ListContextsIn) (*mcp.CallToolResult, ListContextsOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ListContextsOut{}, err
	}
	if len([]rune(in.Query)) > 500 {
		return nil, ListContextsOut{}, errx.Validation("query is longer than 500 characters")
	}
	limit := in.Limit
	if limit <= 0 || limit > contextsMaxLimit {
		limit = contextsDefaultLimit
	}
	ranked, err := c.Rank(ctx, in.Query)
	if err != nil {
		return nil, ListContextsOut{}, err
	}
	out := ListContextsOut{Contexts: []ContextView{}, Total: len(ranked)}
	for i := range ranked {
		if i == limit {
			break
		}
		r := &ranked[i]
		out.Contexts = append(out.Contexts, ContextView{Name: r.Name, Description: r.Description, NeedsDescription: r.NeedsDescription, Score: r.Score})
	}
	return nil, out, nil
}
