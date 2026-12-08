package runnercli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// SecretStore keeps the runner token. On macOS it is the login keychain
// (the owner asked for "keychain, not a file"); elsewhere a 0600 file next
// to the config, which is the best a headless Linux box offers.
type SecretStore interface {
	Get() (string, error)
	Set(token string) error
	Delete() error
}

// keychainService is the keychain item's service name.
const keychainService = "dev.iamhero.runner"

// tokenRe is what a runner token looks like; nothing else is ever handed to
// the security tool (CLAUDE.md: validate before exec).
var tokenRe = regexp.MustCompile(`^ihrn_[A-Za-z0-9_-]{20,100}$`)

// ErrNoToken is a paired config without a token in the store.
var ErrNoToken = errors.New("no runner token stored: run `iamhero runner connect` again")

// NewSecretStore picks the store of this OS. $IAMHERO_RUNNER_TOKEN_FILE
// forces a file (a second, test runner on a Mac whose keychain already
// holds the real runner's token).
func NewSecretStore() SecretStore {
	if p := os.Getenv("IAMHERO_RUNNER_TOKEN_FILE"); p != "" {
		return fileStore{at: p}
	}
	if _, err := exec.LookPath("security"); err == nil {
		return keychain{}
	}
	return fileStore{}
}

type keychain struct{}

func (keychain) Get() (string, error) {
	out, err := exec.Command("security", "find-generic-password", "-s", keychainService, "-a", "token", "-w").Output()
	if err != nil {
		return "", ErrNoToken
	}
	return strings.TrimSpace(string(out)), nil
}

// Set stores the token through `security -i` on stdin, so the value never
// shows up in the process list as a command-line argument.
func (keychain) Set(token string) error {
	if !tokenRe.MatchString(token) {
		return errors.New("refusing to store a token of unexpected shape")
	}
	cmd := exec.Command("security", "-i")
	cmd.Stdin = strings.NewReader(fmt.Sprintf("add-generic-password -U -s %s -a token -l \"iamhero runner\" -w %s\n", keychainService, token))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("keychain: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (keychain) Delete() error {
	if err := exec.Command("security", "delete-generic-password", "-s", keychainService, "-a", "token").Run(); err != nil {
		return fmt.Errorf("keychain delete: %w", err)
	}
	return nil
}

// fileStore keeps the token in a 0600 file: at, else runner.token next to
// the config.
type fileStore struct{ at string }

func (f fileStore) path() (string, error) {
	if f.at != "" {
		return f.at, nil
	}
	p, err := ConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "runner.token"), nil
}

func (f fileStore) Get() (string, error) {
	p, err := f.path()
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(p) //nolint:gosec // our own config path
	if err != nil {
		return "", ErrNoToken
	}
	return strings.TrimSpace(string(raw)), nil
}

func (f fileStore) Set(token string) error {
	p, err := f.path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(token+"\n"), 0o600)
}

func (f fileStore) Delete() error {
	p, err := f.path()
	if err != nil {
		return err
	}
	return os.Remove(p)
}

// WhereToken says where the token is kept, for messages: the keychain, or
// the 0600 file (Linux, or $IAMHERO_RUNNER_TOKEN_FILE).
func WhereToken() string {
	if f, ok := NewSecretStore().(fileStore); ok {
		if p, err := f.path(); err == nil {
			return p + " (mode 600)"
		}
	}
	return "the keychain"
}
