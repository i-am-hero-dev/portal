package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
	"github.com/i-am-hero-dev/agents/providers/claude/runner"

	"iamhero.dev/internal/assistant/protocol"
)

// toolPrefix: the CLI names MCP tools mcp__<server>__<tool>.
const toolPrefix = "mcp__iamhero__"

type server struct {
	slots chan struct{} // concurrency limit
	log   *slog.Logger
}

func newServer(n int, log *slog.Logger) *server {
	return &server{slots: make(chan struct{}, n), log: log}
}

func (s *server) run(w http.ResponseWriter, r *http.Request) {
	var in protocol.RunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, protocol.MaxRequestBytes)).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if (strings.TrimSpace(in.Prompt) == "" && len(in.Files) == 0) || in.MCPURL == "" || in.MCPToken == "" {
		http.Error(w, "prompt, mcp_url and mcp_token are required", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")

	select { // wait for a free slot while the hub is still listening
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-r.Context().Done():
		return
	}

	dir, err := os.MkdirTemp("", "turn-")
	if err != nil {
		writeEvent(w, protocol.Event{Type: protocol.EventError, Message: "no temp dir"})
		return
	}
	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // tmpfs; best effort
	mcpPath, err := writeMCPConfig(dir, in.MCPURL, in.MCPToken)
	if err != nil {
		writeEvent(w, protocol.Event{Type: protocol.EventError, Message: "mcp config"})
		return
	}

	prompt, err := writeFiles(dir, in.Prompt, in.Files)
	if err != nil {
		s.log.Warn("write attachments", "err", err)
		writeEvent(w, protocol.Event{Type: protocol.EventError, Message: "could not read the attached files"})
		return
	}

	setup := setupTurn(&in, dir)
	rn := runner.New(setup.opts...)
	res, err := rn.RunStream(r.Context(), runner.Input{
		Prompt: prompt, SystemPrompt: in.SystemPrompt, Resume: in.Resume,
		MCPConfigPath: mcpPath, WorkDir: dir,
		PermissionMode: setup.mode, ExtraArgs: setup.extra,
	}, func(ev claudecli.StreamEvent, _ int) { s.forward(w, &ev) })
	if _, bad := claudecli.IsAuthError(err); bad {
		s.log.Error("turn failed: API key rejected", "err", err)
		writeEvent(w, protocol.Event{Type: protocol.EventError, Message: "the assistant's API key was rejected; the iamhero developers need to fix it"})
		return
	}
	if err != nil {
		s.log.Warn("turn failed", "err", err)
		writeEvent(w, protocol.Event{Type: protocol.EventError, Message: "the assistant could not finish: " + short(err.Error(), 200)})
		return
	}
	writeEvent(w, protocol.Event{Type: protocol.EventDone, SessionID: res.SessionID, CostUSD: res.TotalCostUSD})
}

// forward turns CLI stream events into protocol events: answer text and
// tool calls of the main agent (sub-agent chatter is skipped).
func (s *server) forward(w http.ResponseWriter, ev *claudecli.StreamEvent) {
	if !ev.IsAssistant() || ev.IsSubagent() {
		return
	}
	msg := ev.AssistantMessage()
	if msg == nil {
		return
	}
	for i := range msg.Content {
		b := &msg.Content[i]
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				writeEvent(w, protocol.Event{Type: protocol.EventText, Text: b.Text})
			}
		case "tool_use":
			if !strings.HasPrefix(b.Name, toolPrefix) {
				continue // CLI-internal calls (e.g. ToolSearch loading tool schemas)
			}
			writeEvent(w, protocol.Event{Type: protocol.EventTool, Tool: strings.TrimPrefix(b.Name, toolPrefix), Input: short(string(b.Input), 300)})
		}
	}
}

// writeMCPConfig writes the per-turn MCP config: only the iamhero server,
// authenticated with the user's short-lived token.
func writeMCPConfig(dir, url, token string) (string, error) {
	cfg := map[string]any{"mcpServers": map[string]any{
		"iamhero": map[string]any{"type": "http", "url": url, "headers": map[string]string{"Authorization": "Bearer " + token}},
	}}
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, "mcp.json")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return "", fmt.Errorf("write mcp config: %w", err)
	}
	return p, nil
}

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
