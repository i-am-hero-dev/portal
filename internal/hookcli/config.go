package hookcli

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// tokenFormat is what a hook token may look like; anything else would be an
// unsafe header value, so the hook stays silent.
var tokenFormat = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// Config is everything the hook needs from its environment. Tests build it
// directly; LoadConfig reads it from the real environment.
type Config struct {
	Token    string // bearer token of the hook
	BaseURL  string // e.g. https://iamhero.dev
	Machine  string // X-Machine header value
	StateDir string // per-user 0700 folder for throttle/signature/session files
	Cwd      string // CLAUDE_PROJECT_DIR or the process cwd
	User     string // os user, sent as _iamhero.os_user
	// SessionsDir is Claude Code's ~/.claude/sessions, where each running
	// claude process keeps its session id and name.
	SessionsDir string
	HTTP        *http.Client
}

// LoadConfig reads the configuration from the environment and the token file.
// ok is false when the hook must do nothing: switched off, or no valid token.
func LoadConfig() (cfg Config, ok bool) {
	if hookDisabled() {
		return Config{}, false
	}
	home, _ := os.UserHomeDir() // empty home only breaks the optional token file and cache path
	token := os.Getenv("IAMHERO_HOOK_TOKEN")
	if token == "" && home != "" {
		if b, err := os.ReadFile(filepath.Join(home, ".config", "iamhero", "hook-token")); err == nil {
			token = strings.Join(strings.Fields(strings.SplitN(string(b), "\n", 2)[0]), "")
		}
	}
	if !tokenFormat.MatchString(token) {
		return Config{}, false
	}
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		cache = filepath.Join(home, ".cache")
	}
	base := os.Getenv("IAMHERO_URL")
	if base == "" {
		base = "https://iamhero.dev"
	}
	return Config{
		Token:    token,
		BaseURL:  strings.TrimRight(base, "/"),
		Machine:  machineLabel(os.Getenv("IAMHERO_MACHINE")),
		StateDir: filepath.Join(cache, "iamhero-hook"),
		Cwd:      projectDir(),
		User:     os.Getenv("USER"),
		HTTP:     &http.Client{},
		// An empty home leaves it empty: the name is then just not sent.
		SessionsDir: claudeSessionsDir(home),
	}, true
}

func hookDisabled() bool { return os.Getenv("IAMHERO_HOOK_DISABLED") == "1" }

// projectDir is the folder the session was started in.
func projectDir() string {
	if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
		return dir
	}
	cwd, _ := os.Getwd() // unknown cwd only blanks the git context
	return cwd
}

// pluginVersionFormat is what a plugin folder name may look like; anything
// else (a dev checkout path, odd characters) is not sent.
var pluginVersionFormat = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,39}$`)

// PluginVersion returns the plugin version from the plugin root path, or "".
// Claude Code sets CLAUDE_PLUGIN_ROOT to …/iamhero/0.1.0-<commit> for the
// plugin's hooks, so the hub can tell which machine runs which build.
func PluginVersion(root string) string {
	v := filepath.Base(strings.TrimRight(root, "/"))
	if !pluginVersionFormat.MatchString(v) {
		return ""
	}
	return v
}

// machineLabel makes the X-Machine value: the given label or the short
// hostname, one line, at most 64 characters (header values may not hold
// control characters).
func machineLabel(given string) string {
	m := given
	if m == "" {
		h, err := os.Hostname()
		if err != nil || h == "" {
			h = "unknown"
		}
		m = strings.SplitN(h, ".", 2)[0]
	}
	m = strings.NewReplacer("\r", "", "\n", "").Replace(m)
	if r := []rune(m); len(r) > 64 {
		m = string(r[:64])
	}
	return m
}

// ensureStateDir creates the state folder as 0700. It lives under the user's
// cache, not /tmp, where a predictable name could be pre-created as a symlink
// by another user. Failure is not fatal: the files that need it just fail too.
func ensureStateDir(dir string) {
	_ = os.MkdirAll(dir, 0o700) // best effort, see above
}

// safeName turns a session id into a file-name part: only [A-Za-z0-9_-],
// at most 100 characters.
func safeName(s string) string {
	b := []rune(s)
	for i, r := range b {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-'
		if !ok {
			b[i] = '_'
		}
	}
	if len(b) > 100 {
		b = b[:100]
	}
	return string(b)
}

func claudeSessionsDir(home string) string {
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".claude", "sessions")
}
