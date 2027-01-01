package hookcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// walMarker switches the WAL check on for a repo. It holds the key of the
	// project whose WAL the sessions of that repo write.
	walMarker = ".iamhero/wal"
	// walBudget bounds the whole check. The plugin gives the hook 10 s, so the
	// answer (or the warning) is out before Claude Code ends the hook.
	walBudget = 7 * time.Second
)

var walKeyRE = regexp.MustCompile(`^[A-Z0-9]{1,20}$`)

// walOutput is what a Stop hook may print. Decision "block" sends Reason to
// the agent; SystemMessage is a warning for the person.
type walOutput struct {
	Decision      string `json:"decision,omitempty"`
	Reason        string `json:"reason,omitempty"`
	SystemMessage string `json:"systemMessage,omitempty"`
}

// checkWAL answers a Stop event of a repo with the marker: when the session
// pushed, deployed or got a finished lane report and has no WAL entry after
// it, the stop is blocked once and the reason says how to write one. nil means
// there is nothing to say. When the hub cannot be asked the stop passes with a
// warning: a hook that blocks on an outage would trap the session. The hub
// decides, never the transcript: a wal_append there may have failed.
func checkWAL(ctx context.Context, cfg Config, payload []byte) *walOutput {
	hook, ok := decodeObject(payload)
	if !ok {
		return nil
	}
	event, _ := hook["hook_event_name"].(string)
	session, _ := hook["session_id"].(string)
	path, _ := hook["transcript_path"].(string)
	again, _ := hook["stop_hook_active"].(bool)
	// The Pi extension ignores what a hook prints, so its sessions are not checked.
	if event != "Stop" || again || session == "" || path == "" || strings.HasPrefix(session, piSessionPrefix) {
		return nil
	}
	marker, ok := findWALMarker(cfg.Cwd)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, walBudget)
	defer cancel()
	ev, err := lastWALEvent(ctx, cfg.Cwd, path)
	if err != nil {
		return walSkipped("the transcript could not be read in time", "A push, merge or deploy")
	}
	if ev == nil {
		return nil
	}
	key, err := readWALKey(marker)
	if err != nil {
		return walSkipped(err.Error(), "A "+ev.what)
	}
	found, err := walEntryAfter(ctx, cfg, key, session, ev.at)
	switch {
	case err != nil:
		return walSkipped("iamhero could not be asked ("+err.Error()+")", "A "+ev.what)
	case found:
		return nil
	}
	return &walOutput{Decision: "block", Reason: walReason(ev.what, key, session)}
}

func walSkipped(why, what string) *walOutput {
	return &walOutput{SystemMessage: "WAL check skipped: " + why + ". " + what + " may have happened without a WAL entry."}
}

func walReason(what, key, session string) string {
	return fmt.Sprintf("A %s happened and this session has no %s WAL entry after it. Append one with the wal_append tool: "+
		`{"project_key":%q,"title":...,"kind":RESULT|DECISION|LIVE|NOTE,"body":...,"task_keys":[...],"commits":[...],"session_id":%q}. `+
		"Say what was observed with [source: ...], decisions with why, negative results, open items with who does them and done-check. "+
		"The owner does not read the WAL: what waits for them is an ask_owner on the task, with owner_hands and its kind for a secret, an account, money or access. Pass the session_id above, or the hook cannot find the entry. If nothing changed the project state, "+
		"append a one-line DECISION entry saying so.", what, key, key, session)
}

// findWALMarker looks for the marker in dir and its parents, up to the root of
// the repo dir is in.
func findWALMarker(dir string) (string, bool) {
	for dir != "" {
		p := filepath.Join(dir, walMarker)
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p, true
		}
		_, err := os.Stat(filepath.Join(dir, ".git")) // a folder, or a file in a worktree
		parent := filepath.Dir(dir)
		if err == nil || parent == dir {
			return "", false
		}
		dir = parent
	}
	return "", false
}

func readWALKey(marker string) (string, error) {
	f, err := os.Open(marker) //nolint:gosec // a fixed name inside the session's own repo
	if err != nil {
		return "", errors.New(walMarker + " cannot be read")
	}
	defer func() { _ = f.Close() }() // read only
	b, err := io.ReadAll(io.LimitReader(f, 256))
	key := strings.ToUpper(strings.TrimSpace(string(b)))
	if err != nil || !walKeyRE.MatchString(key) {
		return "", errors.New(walMarker + " must hold one project key, e.g. DEMO")
	}
	return key, nil
}

// walEntryAfter asks the hub whether the session wrote an entry after since.
func walEntryAfter(ctx context.Context, cfg Config, key, session string, since time.Time) (bool, error) {
	args := map[string]any{"project_key": key, "session_id": session, "limit": 1}
	if !since.IsZero() {
		args["since"] = since.Format(time.RFC3339Nano)
	}
	var out struct {
		Entries []json.RawMessage `json:"entries"`
	}
	err := callTool(ctx, cfg, "wal_read", args, &out)
	if errors.Is(err, errToolRefused) {
		err = errors.New("it refused to read the WAL of " + key)
	}
	return len(out.Entries) > 0, err
}
