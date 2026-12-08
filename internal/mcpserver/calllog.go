// Package mcpserver — calllog.go writes one log line per tool call.
//
// The HTTP log only shows "POST /mcp 200", so a change made by some agent
// could not be traced (HERO-68: PADAWAN-1 was reset to todo at 15:33:24 by an
// unknown MCP call). The line names the tool, the token (id and name, never
// its value), the task key if the call names one, the outcome and the
// duration. Arguments and results are not logged: agents write free text
// there, which may hold private data or secrets.
package mcpserver

import (
	"context"
	"encoding/json"
	"regexp"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// logKeyRe accepts only task-key shaped values, so a mistyped or hostile
// task_key never puts arbitrary text into the log.
var logKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,15}-[0-9]{1,9}$`)

// keyArgs are the argument names that hold the task a call is about.
type keyArgs struct {
	TaskKey   string `json:"task_key"`
	TargetKey string `json:"target_key"`
}

// callLogMiddleware logs tools/call requests; other methods pass through.
func callLogMiddleware(log *zap.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if !ok || method != "tools/call" || call.Params == nil {
				return next(ctx, method, req)
			}
			start := utc.Now()
			res, err := next(ctx, method, req)
			log.Info("mcp tool call", callFields(ctx, call.Params, res, err, utc.Now().Sub(start))...)
			return res, err
		}
	}
}

// callFields builds the log fields; split out so it can be tested without
// a running server.
func callFields(ctx context.Context, p *mcp.CallToolParamsRaw, res mcp.Result, err error, took time.Duration) []zap.Field {
	who := actor.FromContext(ctx, tenant.Get(ctx))
	fields := []zap.Field{
		zap.String("tool", p.Name),
		zap.String("actorType", string(who.Type)),
		zap.String("actorID", who.ID),
		zap.String("actorName", who.Name),
		zap.Duration("took", took),
	}
	var args keyArgs
	if len(p.Arguments) > 0 && json.Unmarshal(p.Arguments, &args) == nil {
		for _, k := range []string{args.TaskKey, args.TargetKey} {
			if logKeyRe.MatchString(k) {
				fields = append(fields, zap.String("taskKey", k))
				break
			}
		}
	}
	outcome := "ok"
	switch r, _ := res.(*mcp.CallToolResult); {
	case err != nil:
		outcome = "protocol_error"
	case r != nil && r.IsError:
		outcome = "tool_error"
	}
	return append(fields, zap.String("outcome", outcome))
}
