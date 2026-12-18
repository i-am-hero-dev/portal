package runnercli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"iamhero.dev/internal/runner/model"
)

// authRunner returns the stdout of `claude auth status --json` for the
// config folder dir. Tests replace it.
type authRunner func(ctx context.Context, dir string) (string, error)

func realAuth(ctx context.Context, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, "claude", "auth", "status", "--json") //nolint:gosec // a fixed command; dir goes in the environment, not the arguments
	cmd.Env = authEnv(os.Environ(), dir, homeDir())
	// Stdout only: when signed out claude may exit non-zero with the answer on
	// stdout, which is still read. Nothing of the output is ever logged.
	out, err := cmd.Output()
	return string(out), err
}

// authEnv is the environment for `claude auth status` on the folder dir. Claude
// keeps the default folder's login under a different name than any folder
// named by CLAUDE_CONFIG_DIR, so asking about ~/.claude with the variable set
// to it answers "not logged in" even when it is: for the default folder the
// variable is removed, for any other it is set to that folder.
func authEnv(base []string, dir, home string) []string {
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if !strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			env = append(env, kv)
		}
	}
	if home == "" || filepath.Clean(dir) != filepath.Join(home, ".claude") {
		env = append(env, "CLAUDE_CONFIG_DIR="+dir)
	}
	return env
}

// authStatus is the part of `claude auth status` the runner reads. The
// account ids and the login's expiry are not read at all.
type authStatus struct {
	LoggedIn         bool   `json:"loggedIn"`
	Email            string `json:"email"`
	OrgID            string `json:"orgId"`
	OrgName          string `json:"orgName"`
	SubscriptionType string `json:"subscriptionType"`
	PlanTier         string `json:"planTier"`
}

// profileAccount is who is signed in to one profile. The raw fields stay in
// this struct on the machine; Profile (what is sent) carries the masked ones.
type profileAccount struct {
	login string
	email string // masked
	org   string // e-mails in it masked
	plan  string
	// identity compares two profiles for "the same account"; it holds the raw
	// address and organisation id, so it is never sent, logged or printed.
	identity string
}

// parseAccount reads the JSON of `claude auth status`. A text that is not
// that JSON is "unknown" (login ""): the runner reports nothing rather than
// guess.
func parseAccount(out string) profileAccount {
	var st authStatus
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		return profileAccount{}
	}
	if !st.LoggedIn {
		return profileAccount{login: model.LoginOut}
	}
	plan := st.PlanTier
	if plan == "" {
		plan = st.SubscriptionType
	}
	return profileAccount{
		login:    model.LoginIn,
		email:    model.MaskEmail(st.Email),
		org:      model.MaskEmails(st.OrgName),
		plan:     plan,
		identity: strings.ToLower(st.Email) + "|" + st.OrgID,
	}
}

// accountTTL is how long an answer is kept: the account of a folder changes
// when the owner logs in again, and asking claude costs a process start.
const accountTTL = 5 * time.Minute

// accountTimeout caps one `claude auth status`.
const accountTimeout = 5 * time.Second

// ProfileReader reports the profiles with their accounts. It keeps each
// answer for accountTTL, so the 30-second hello does not start claude every
// time.
type ProfileReader struct {
	auth authRunner
	now  func() time.Time
	// limits reads each profile's cached usage; nil reports none (tests).
	limits *LimitsReader

	mu    sync.Mutex
	cache map[string]cachedAccount
}

type cachedAccount struct {
	acct profileAccount
	at   time.Time
}

// NewProfileReader reads accounts with the real `claude`.
func NewProfileReader() *ProfileReader {
	return &ProfileReader{auth: realAuth, now: time.Now, cache: map[string]cachedAccount{}, limits: NewLimitsReader()}
}

// account returns the account of the folder dir, from the cache when fresh.
func (r *ProfileReader) account(ctx context.Context, dir string) profileAccount {
	r.mu.Lock()
	c, ok := r.cache[dir]
	r.mu.Unlock()
	if ok && r.now().Sub(c.at) < accountTTL {
		return c.acct
	}
	ctx, cancel := context.WithTimeout(ctx, accountTimeout)
	defer cancel()
	out, _ := r.auth(ctx, dir) // an error is read as an unknown account below, with whatever stdout gave
	acct := parseAccount(out)
	r.mu.Lock()
	r.cache[dir] = cachedAccount{acct: acct, at: r.now()}
	r.mu.Unlock()
	return acct
}
