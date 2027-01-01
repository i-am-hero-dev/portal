package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// SessionRetrier continues a runner session that lost its agent; implemented
// by the Runs adapter.
type SessionRetrier interface {
	RetrySession(ctx context.Context, taskID bson.ObjectID) (*RunView, error)
}

// RetrySessionIn is the retry_session input.
type RetrySessionIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
}

// retrySession is for the owner only: an agent that could continue sessions
// could undo the stop that made a person look.
func (s *Server) retrySession(ctx context.Context, _ *mcp.CallToolRequest, in RetrySessionIn) (*mcp.CallToolResult, StartRunOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksDispatch); err != nil {
		return nil, StartRunOut{}, err
	}
	if err := requireOwnerTokenFor(ctx, "retry sessions"); err != nil {
		return nil, StartRunOut{}, err
	}
	retrier, ok := s.cfg.Runs.(SessionRetrier)
	if !ok {
		return nil, StartRunOut{}, errx.Validation("runs are not available on this server")
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, StartRunOut{}, err
	}
	v, err := retrier.RetrySession(ctx, t.ID)
	if err != nil {
		return nil, StartRunOut{}, err
	}
	return nil, StartRunOut{TaskKey: t.Key, Run: v}, nil
}
