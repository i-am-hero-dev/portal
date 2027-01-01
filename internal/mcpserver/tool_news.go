// Package mcpserver — tool_news.go tells a running session that the tools changed.
//
// A client reads the list of tools once, when it connects. After a deploy that
// adds a tool, a session that was open before it did not see the tool until
// somebody connected it again. MCP has a notification for that, but this server
// keeps no connection to send it on, so the answer of the session's next call
// carries it: a stream with the notification first and the answer after it.
// Claude Code then reads the list again by itself. Codex ignores it: there the
// runner makes the open threads connect again (sessionrelay, codex_tools.go).
package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// toldAgainAfter is how long a session that has not read the new list is left
// alone before it is told again: a client that ignores the notification would
// otherwise get it with every call.
const toldAgainAfter = 10 * time.Minute

const toolsChanged = `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`

// ToolLists remembers the build whose tools each session has read.
type ToolLists interface {
	// Read notes that the session has read the tools of this build.
	Read(ctx context.Context, session, build string) error
	// Tell reports whether to tell the session now that it has not read the tools
	// of this build. It says yes once in the given time.
	Tell(ctx context.Context, session, build string, again time.Duration) (bool, error)
}

type toolNews struct {
	lists ToolLists
	build string // of this hub
	log   *zap.Logger
}

// WithToolNews lets the server tell running sessions to read its tools again when
// they have those of another build.
func (s *Server) WithToolNews(l ToolLists, build string) *Server {
	s.news = &toolNews{lists: l, build: build, log: s.cfg.Logger}
	return s
}

// after looks at an answer that is ready to go out: a list is noted, and the
// answer of a call gets the notification when the session needs it. A failure
// here only means that the session is not told.
func (n *toolNews) after(c fiber.Ctx, method string) {
	if n == nil || c.Response().StatusCode() != http.StatusOK {
		return
	}
	ctx := c.Context()
	session := actor.FromContext(ctx, tenant.Get(ctx)).ID
	// Without its own name a session cannot be told apart from others of the token.
	if !strings.Contains(session, "#") {
		return
	}
	log := logctx.L(ctx, n.log)
	switch method {
	case "tools/list":
		if !bytes.Contains(c.Response().Body(), []byte(`"result":`)) { // refused with an error
			return
		}
		if err := n.lists.Read(ctx, session, n.build); err != nil {
			log.Warn("not noted that the session has read the tools", zap.Error(err))
		}
	case "tools/call":
		body, ok := withToolsChanged(c)
		if !ok {
			return
		}
		tell, err := n.lists.Tell(ctx, session, n.build, toldAgainAfter)
		if err != nil {
			log.Warn("not known which tools the session has read", zap.Error(err))
			return
		}
		if tell {
			c.Response().Header.SetContentType("text/event-stream")
			c.Response().SetBody(body)
			log.Info("session told to read the tools again", zap.String("build", n.build))
		}
	}
}

// takesStream reports whether an Accept header names event streams and does not
// refuse them with q=0. A stream sent to a client that cannot read it would lose
// the answer of a call that has run.
func takesStream(accept string) bool {
	for part := range strings.SplitSeq(accept, ",") {
		kind, params, err := mime.ParseMediaType(part)
		if err != nil || kind != "text/event-stream" {
			continue
		}
		q, given := params["q"]
		if !given {
			return true
		}
		weight, err := strconv.ParseFloat(q, 64)
		return err == nil && weight > 0
	}
	return false
}

// withToolsChanged is the JSON answer as a stream that has the notification before
// it. ok is false when the client takes no stream or the answer is not JSON.
func withToolsChanged(c fiber.Ctx) (stream []byte, ok bool) {
	if !takesStream(c.Get(fiber.HeaderAccept)) ||
		!bytes.HasPrefix(c.Response().Header.ContentType(), []byte("application/json")) {
		return nil, false
	}
	var out bytes.Buffer
	out.WriteString("event: message\ndata: " + toolsChanged + "\n\nevent: message\ndata: ")
	// An event ends at a line end, so the answer has to be one line.
	if err := json.Compact(&out, c.Response().Body()); err != nil {
		return nil, false
	}
	out.WriteString("\n\n")
	return out.Bytes(), true
}
