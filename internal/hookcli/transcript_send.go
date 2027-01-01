package hookcli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	transcriptURLPath = "/api/v1/agent-sessions/transcript"
	transcriptTimeout = 30 * time.Second
)

// SendTranscript uploads the session transcript on Stop/SubagentStop. Of a Pi
// session only the token use is sent, never the conversation.
//
// It is idempotent (the server upserts by session id), and skips the upload
// when the transcript files did not grow since the last successful one: the
// signature of the last success is kept in the state dir. An accepted delta
// remains pending until an identical Stop confirms that it was cleaned. State is written only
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
	// Nested sessions inherit the environment but publish their own transcripts.
	if session == os.Getenv("IAMHERO_RUNNER_SESSION_ID") {
		return
	}
	if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
		return
	}
	isPi := strings.HasPrefix(session, piSessionPrefix)
	files := []string{path}
	if !isPi {
		files = transcriptFiles(path)
	}
	sig := signature(files)
	stateFile := filepath.Join(cfg.StateDir, "iamhero-transcript-"+safeName(session)+".sig")
	var previous transcriptState
	if old, err := os.ReadFile(stateFile); err == nil {
		if string(old) == sig {
			return
		}
		if json.Unmarshal(old, &previous) == nil && previous.Signature == sig {
			if previous.PendingBase == nil {
				return
			}
			previous.Cursor = *previous.PendingBase
		}
	}
	cwd := cfg.Cwd
	if c, _ := hook["cwd"].(string); c != "" {
		cwd = c
	}
	remote := Redact(gitOut(ctx, cwd, "remote", "get-url", "origin"))
	branch := gitOut(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	var body []byte
	if isPi {
		body = buildPiBody(session, path, cwd, remote, branch)
	} else {
		body = buildBody(hook, files, map[string]any{"cwd": cwd, "git_remote": remote, "git_branch": branch})
	}
	if body == nil {
		return
	}
	receipt, err := sendTranscriptBody(ctx, cfg, body, previous.Cursor)
	if err != nil {
		return
	}
	receipt.Signature = sig
	state, err := json.Marshal(receipt)
	if err == nil {
		_ = os.WriteFile(stateFile, state, 0o600) // losing it only causes a full upload
	}
}
