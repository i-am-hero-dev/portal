// Package sessionchannel is the Claude Code channel of iamhero: a tiny MCP
// server that `claude` starts over stdio, which polls the hub for messages
// addressed to its session and pushes them into the session as channel
// events. Unlike the hook (which only runs when the session takes a step),
// a channel event wakes an idle session.
//
// Claude Code channels are a research preview: the session must be started
// with `--dangerously-load-development-channels server:iamhero-channel`.
// Without the flag Claude Code drops the events silently, and the messages
// stay queued for the hook, so nothing is lost either way.
//
// The MCP side is written by hand (newline-delimited JSON-RPC on stdin and
// stdout) because the channel needs three things only: answer initialize
// with the channel capability, answer ping, and send one notification type.
package sessionchannel

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
)

// ServerName is the MCP server name Claude Code knows the channel by; it
// is also the `source` attribute of the <channel> tag the model sees.
const ServerName = "iamhero-channel"

// instructions are shown to the model when the channel connects.
const instructions = "Messages from iamhero arrive as <channel source=\"" + ServerName + "\">. " +
	"They come from the owner (typed on the iamhero Sessions page or sent by the iamhero dispatcher), " +
	"not from the person at this terminal. Read them and act on them; no reply through the channel is expected."

// rpcMessage is one JSON-RPC frame, request or notification (ID absent).
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// rpcReply is a response to a request.
type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Server speaks MCP on in/out. Writes are serialised: replies come from
// the read loop, notifications from the poller.
type Server struct {
	in      io.Reader
	out     io.Writer
	mu      sync.Mutex
	version string
}

// NewServer creates a server; version goes to serverInfo.
func NewServer(in io.Reader, out io.Writer, version string) *Server {
	return &Server{in: in, out: out, version: version}
}

// Serve reads requests until in closes (Claude Code exited) or ctx ends.
// ready is closed once the client sent notifications/initialized: only
// then may the poller push events.
func (s *Server) Serve(ctx context.Context, ready chan<- struct{}) error {
	sc := bufio.NewScanner(s.in)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	signalled := false
	for sc.Scan() {
		if ctx.Err() != nil {
			break
		}
		var m rpcMessage
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue // not JSON-RPC: ignore, never die on a bad line
		}
		if m.Method == "notifications/initialized" && !signalled {
			signalled = true
			close(ready)
			continue
		}
		if len(m.ID) == 0 {
			continue // other notifications need no answer
		}
		if err := s.write(s.reply(&m)); err != nil {
			return err
		}
	}
	return sc.Err()
}

// reply builds the answer to one request.
func (s *Server) reply(m *rpcMessage) rpcReply {
	r := rpcReply{JSONRPC: "2.0", ID: m.ID}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p) //nolint:errcheck // a missing version falls back below
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		r.Result = map[string]any{
			"protocolVersion": p.ProtocolVersion, // echo: we use nothing version-specific
			"capabilities":    map[string]any{"experimental": map[string]any{"claude/channel": map[string]any{}}},
			"serverInfo":      map[string]any{"name": ServerName, "version": s.version},
			"instructions":    instructions,
		}
	case "ping":
		r.Result = map[string]any{}
	default:
		r.Error = &rpcError{Code: -32601, Message: "method not found: " + m.Method}
	}
	return r
}

// Push sends one channel event: content becomes the body of the
// <channel> tag. Claude Code gives no acknowledgement.
func (s *Server) Push(content string) error {
	return s.write(map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/claude/channel",
		"params":  map[string]any{"content": content, "meta": map[string]string{"from": "iamhero"}},
	})
}

func (s *Server) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode mcp frame: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.out.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("write mcp frame: %w", err)
	}
	return nil
}
