package hookcli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"iamhero.dev/pkg/mcptool"
	"iamhero.dev/pkg/utc"
)

const (
	// throttleWindow: PostToolUse fires after every tool call; at most one per
	// session per window is sent.
	throttleWindow = 30 * time.Second
	// eventURLPath is the hub endpoint that records session liveness.
	eventURLPath = "/api/v1/agent-events"
	// maxEventBody keeps the request under the 256 KB server cap.
	maxEventBody = 240 * 1024
	eventTimeout = 3 * time.Second
	gitTimeout   = 2 * time.Second
)

// alwaysSent reports the tools that change the task binding (claim_task,
// release_task, under the hand-added or the plugin server name); they bypass
// the throttle, or a claim inside the window never reaches the hub.
func alwaysSent(tool string) bool {
	return mcptool.IsIamhero(tool, "claim_task") || mcptool.IsIamhero(tool, "release_task")
}

// marshalNoEscape is json.Marshal without HTML escaping (< > & stay as is)
// and without the trailing newline.
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// decodeObject decodes a JSON object keeping numbers exact (json.Number).
func decodeObject(payload []byte) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}

// throttled reports whether a PostToolUse event must be skipped, and touches
// the per-session state file when the event is going to be sent. A state file
// that cannot be read or written never stops the event.
func throttled(cfg Config, session, event, tool string) bool {
	state := filepath.Join(cfg.StateDir, "iamhero-hook-"+safeName(session)+".ts")
	if event == "PostToolUse" && !alwaysSent(tool) {
		if st, err := os.Stat(state); err == nil && utc.Now().Sub(st.ModTime()) < throttleWindow {
			return true
		}
	}
	if f, err := os.Create(state); err == nil { // create/truncate bumps mtime
		_ = f.Close() // an empty marker file: nothing to flush
	}
	return false
}

// gitOut runs `git -C dir args...` with a short timeout; any failure gives "".
func gitOut(ctx context.Context, dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	// dir and args come from the hook environment and fixed git subcommands; no shell is involved.
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output() //nolint:gosec // see above
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// BuildEventBody returns the request body for an event payload, or nil when
// the event must not be sent (bad payload, no session, throttled). It adds the
// _iamhero git context and redacts and caps every string; if the body is still
// near the server cap it cuts harder instead of losing the event.
func BuildEventBody(ctx context.Context, cfg Config, payload []byte) []byte {
	return eventBodyWithin(ctx, cfg, payload, mcpHeadersTimeout)
}

// eventBodyWithin is BuildEventBody with the time the header script may take.
func eventBodyWithin(ctx context.Context, cfg Config, payload []byte, headersTimeout time.Duration) []byte {
	data, ok := decodeObject(payload)
	if !ok {
		return nil
	}
	session, _ := data["session_id"].(string)
	event, _ := data["hook_event_name"].(string)
	tool, _ := data["tool_name"].(string)
	if session == "" || throttled(cfg, session, event, tool) {
		return nil
	}
	pluginRoot, parents := os.Getenv("CLAUDE_PLUGIN_ROOT"), strings.Fields(os.Getenv(parentsEnv))
	data["_iamhero"] = map[string]any{
		"git_remote": gitOut(ctx, cfg.Cwd, "remote", "get-url", "origin"),
		"git_branch": gitOut(ctx, cfg.Cwd, "rev-parse", "--abbrev-ref", "HEAD"),
		"git_head":   gitOut(ctx, cfg.Cwd, "rev-parse", "HEAD"),
		"os_user":    cfg.User,
		// Where the session works, for "which project is this session in".
		"start_dir": startDir(cfg.Cwd),
		"repo_root": repoRoot(ctx, cfg.Cwd),
		// Claude Code's own name for the session, shown on the Sessions page.
		"session_name": SessionName(cfg.SessionsDir, session),
		// What the session's MCP calls name themselves with.
		"mcp_session": mcpSession(ctx, headersTimeout, pluginRoot, parents),
		// Where its process runs, for "which of my tabs is this".
		"process": sessionProcess(ctx, parents),
		// Which plugin build sent this, so plugin updates show on the hub.
		"plugin_version": PluginVersion(pluginRoot),
	}
	var body []byte
	for _, n := range []int{16 * 1024, 4 * 1024, 1024} {
		b, err := marshalNoEscape(cleanValue(data, "", n))
		if err != nil {
			return nil
		}
		body = b
		if len(body) < maxEventBody {
			break
		}
	}
	return body
}

// post sends a JSON body with the hook's headers. Errors are returned for the
// caller to decide; the hook itself ignores them.
func post(ctx context.Context, cfg Config, path string, body []byte, gz bool, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := postResponse(ctx, cfg, path, body, gz, nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }() // response body is not used
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &statusError{code: resp.StatusCode}
	}
	return nil
}

func postResponse(ctx context.Context, cfg Config, path string, body []byte, gz bool, headers http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Machine", cfg.Machine)
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	for key, values := range headers {
		req.Header[key] = values
	}
	return cfg.HTTP.Do(req)
}

// statusError is a non-2xx answer; the transcript signature is kept only after
// a 2xx, so a failed upload is retried on the next Stop.
type statusError struct{ code int }

func (e *statusError) Error() string { return "hub answered " + http.StatusText(e.code) }

// SendEvent builds and posts the liveness event for a payload.
func SendEvent(ctx context.Context, cfg Config, payload []byte) {
	body := BuildEventBody(ctx, cfg, payload)
	if body == nil {
		return
	}
	_ = post(ctx, cfg, eventURLPath, body, false, eventTimeout) // fire and forget: a hook never fails the session
}
