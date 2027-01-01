package push

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// CodeTTL is how long a one-time pairing code lives.
const CodeTTL = 15 * time.Minute

// TokenPrefix marks a push token, so it is never mistaken for a hub token
// or a vault link when it shows up in a log or a paste.
const TokenPrefix = "ihp_"

// ErrBadCode: the pairing code is unknown, used or expired. One message for
// all three, so a guess learns nothing.
var ErrBadCode = errors.New("pairing code is not valid")

// targetRe is a mirror's target folder name: one plain segment inside the
// vault. No dots at the start (those folders are never served or pushed), no
// slashes, no spaces at the edges.
var targetRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidTarget reports whether name can be a push target folder.
func ValidTarget(name string) bool { return targetRe.MatchString(name) }

// grant is one source machine's permission to write one folder. Only hashes
// are stored: the file is readable by whoever runs the proxy, but a copy of
// it cannot push.
type grant struct {
	Name      string `json:"name"`                 // target subfolder
	CodeHash  string `json:"code_hash,omitempty"`  // open pairing code, if any
	CodeExp   int64  `json:"code_exp,omitempty"`   // unix seconds
	TokenHash string `json:"token_hash,omitempty"` // the paired machine's token
}

type grantFile struct {
	Grants []grant `json:"grants"`
}

// Store keeps the grants in a small JSON file next to the proxy's state. The
// CLI (push-grant, push-revoke) and the running proxy (enroll exchange)
// both use it, so every call re-reads the file; writes replace it
// atomically with mode 0600. Two writers at the very same instant could lose
// one change: grants are made by hand, so this is accepted.
type Store struct {
	path string
	mu   sync.Mutex
}

// OpenStore returns a store backed by path; the file is created on first write.
func OpenStore(path string) *Store { return &Store{path: path} }

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (s *Store) load() (grantFile, error) {
	var f grantFile
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, fmt.Errorf("read push grants: %w", err)
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		return f, fmt.Errorf("decode push grants %s: %w", s.path, err)
	}
	return f, nil
}

func (s *Store) save(f grantFile) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("encode push grants: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("push grants dir: %w", err)
	}
	tmp := s.path + ".tmp"
	if err = os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write push grants: %w", err)
	}
	if err = os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("replace push grants: %w", err)
	}
	return nil
}

// NewCode opens a pairing for target and returns the one-time code. A second
// code for the same target replaces the first; an already paired machine
// keeps working until the new code is used.
func (s *Store) NewCode(target string, now time.Time) (string, error) {
	if !ValidTarget(target) {
		return "", fmt.Errorf("target %q: use letters, digits, dot, dash or underscore, starting with a letter or digit", target)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return "", err
	}
	code := rand.Text()
	g := &grant{Name: target}
	for i := range f.Grants {
		if f.Grants[i].Name == target {
			g = &f.Grants[i]
		}
	}
	g.CodeHash, g.CodeExp = hashOf(code), now.Add(CodeTTL).Unix()
	if g.TokenHash == "" && !hasGrant(f, target) {
		f.Grants = append(f.Grants, *g)
	}
	if err = s.save(f); err != nil {
		return "", err
	}
	return code, nil
}

func hasGrant(f grantFile, name string) bool {
	for i := range f.Grants {
		if f.Grants[i].Name == name {
			return true
		}
	}
	return false
}

// Exchange trades a pairing code for a push token and the target folder it
// is bound to. The code is spent, and a token of an earlier pairing of the
// same target stops working.
func (s *Store) Exchange(code string, now time.Time) (token, target string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return "", "", err
	}
	h := hashOf(code)
	for i := range f.Grants {
		g := &f.Grants[i]
		if g.CodeHash == "" || subtle.ConstantTimeCompare([]byte(g.CodeHash), []byte(h)) != 1 || now.Unix() > g.CodeExp {
			continue
		}
		token = TokenPrefix + rand.Text() + rand.Text()
		g.TokenHash, g.CodeHash, g.CodeExp = hashOf(token), "", 0
		if err = s.save(f); err != nil {
			return "", "", err
		}
		return token, g.Name, nil
	}
	return "", "", ErrBadCode
}

// Target returns the folder a token may write, and false for an unknown token.
func (s *Store) Target(token string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil || token == "" {
		return "", false
	}
	h := hashOf(token)
	for i := range f.Grants {
		g := &f.Grants[i]
		if g.TokenHash != "" && subtle.ConstantTimeCompare([]byte(g.TokenHash), []byte(h)) == 1 {
			return g.Name, true
		}
	}
	return "", false
}

// Revoke removes the grant of target: its token and any open code stop
// working. The mirrored files stay where they are.
func (s *Store) Revoke(target string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	kept := f.Grants[:0]
	for _, g := range f.Grants {
		if g.Name != target {
			kept = append(kept, g)
		}
	}
	if len(kept) == len(f.Grants) {
		return fmt.Errorf("no push grant for %q", target)
	}
	f.Grants = kept
	return s.save(f)
}
