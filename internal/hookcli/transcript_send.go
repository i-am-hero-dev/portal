package hookcli

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

const (
	transcriptURLPath = "/api/v1/agent-sessions/transcript"
	transcriptTimeout = 30 * time.Second
)

// SendTranscript uploads the session transcript on Stop/SubagentStop.
//
// It is idempotent (the server upserts by session id), and skips the upload
// when the transcript files did not grow since the last successful one: the
// signature of the last success is kept in the state dir, and written only
// after a 2xx answer, so a failed upload is retried on the next Stop.
func SendTranscript(ctx context.Context, cfg Config, payload []byte) {
	hook, ok := decodeObject(payload)
	if !ok {
		return
	}
	event, _ := hook["hook_event_name"].(string)
	session, _ := hook["session_id"].(string)
	path, _ := hook["transcript_path"].(string)
	if event != "Stop" && event != "SubagentStop" || session == "" || path == "" {
		return
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return
	}
	files := transcriptFiles(path)
	sig := signature(files)
	stateFile := filepath.Join(cfg.StateDir, "iamhero-transcript-"+safeName(session)+".sig")
	if old, err := os.ReadFile(stateFile); err == nil && string(old) == sig {
		return // nothing new since the last successful send
	}
	cwd := cfg.Cwd
	if c, _ := hook["cwd"].(string); c != "" {
		cwd = c
	}
	body := buildBody(hook, files, map[string]any{
		"cwd":        cwd,
		"git_remote": Redact(gitOut(ctx, cwd, "remote", "get-url", "origin")),
		"git_branch": gitOut(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD"),
	})
	if body == nil {
		return
	}
	gz, err := gzipBytes(body)
	if err != nil {
		return
	}
	if post(ctx, cfg, transcriptURLPath, gz, true, transcriptTimeout) == nil {
		_ = os.WriteFile(stateFile, []byte(sig), 0o600) // a lost signature only means one extra upload
	}
}
