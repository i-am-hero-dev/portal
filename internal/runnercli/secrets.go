package runnercli

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runsecret/model"
	"iamhero.dev/pkg/sealbox"
)

// Run secrets (HERO-166). The hub holds only blobs sealed for this runner's
// public key; the private key lives in a 0600 file next to the config, never
// in the data folder (a backup or a run folder must not carry it).

// keyFilePath is where the runner's private key is kept:
// $IAMHERO_RUNNER_KEY_FILE, else runner.key next to the config.
func keyFilePath() (string, error) {
	if p := os.Getenv("IAMHERO_RUNNER_KEY_FILE"); p != "" {
		return p, nil
	}
	cfg, err := ConfigPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(cfg), "runner.key"), nil
}

// loadKey reads the key pair, making the file on first use. A file that
// others can read is refused: it means the key may already be known.
func loadKey() (pub, priv *[sealbox.KeySize]byte, err error) {
	path, err := keyFilePath()
	if err != nil {
		return nil, nil, err
	}
	raw, err := os.ReadFile(path) //nolint:gosec // our own config path
	if errors.Is(err, os.ErrNotExist) {
		return makeKey(path)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read the runner key: %w", err)
	}
	if st, serr := os.Stat(path); serr == nil && st.Mode().Perm()&0o077 != 0 {
		return nil, nil, fmt.Errorf("%s is readable by others: chmod 600 it, or delete it and re-enter the run secrets on the hub", path)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(b) != sealbox.KeySize {
		return nil, nil, fmt.Errorf("%s is not a runner key (32 bytes of hex)", path)
	}
	priv = new([sealbox.KeySize]byte)
	copy(priv[:], b)
	pub, err = sealbox.PublicOf(priv)
	if err != nil {
		return nil, nil, err
	}
	return pub, priv, nil
}

// makeKey generates the pair and writes the private half, 0600, exclusively
// (a second process racing us loses and reads the winner's file).
func makeKey(path string) (pub, priv *[sealbox.KeySize]byte, err error) {
	pub, priv, err = sealbox.GenerateKey()
	if err != nil {
		return nil, nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, fmt.Errorf("make the key folder: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // our own config path
	if errors.Is(err, os.ErrExist) {
		return loadKey()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("write the runner key: %w", err)
	}
	_, werr := f.WriteString(hex.EncodeToString(priv[:]) + "\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return nil, nil, fmt.Errorf("write the runner key: %w", werr)
	}
	return pub, priv, nil
}

// PublicKey is the runner's public key in the hello form, "" when the key
// file cannot be used (the error says why; hello then omits the key).
func PublicKey() (string, error) {
	pub, _, err := loadKey()
	if err != nil {
		return "", err
	}
	return sealbox.EncodeKey(pub), nil
}

// needs is the sorted, de-duplicated union of the names the recipes ask for.
func needs(rcs []*Recipe) []string {
	set := map[string]bool{}
	for _, rc := range rcs {
		for _, n := range rc.Needs {
			set[n] = true
		}
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// checkNeeds validates a recipe's `needs` (names only; the same rule as the
// hub applies when the owner enters a key).
func checkNeeds(list []string) error {
	if len(list) > 20 {
		return fmt.Errorf("needs lists %d secrets, at most 20", len(list))
	}
	seen := map[string]bool{}
	for _, n := range list {
		if why := model.ValidName(n); why != "" {
			return fmt.Errorf("needs: %q: %s", n, why)
		}
		if seen[n] {
			return fmt.Errorf("needs: %s is listed twice", n)
		}
		seen[n] = true
	}
	return nil
}

// openSecrets opens the sealed blobs of the run that the recipes need and
// returns name → value, held in memory only. A secret that is missing (not
// set, or sealed for another runner or key) fails the whole run before
// anything starts; the message names the keys, never a value.
func openSecrets(r *proto.Run, rcs []*Recipe) (map[string]string, error) {
	return openNamed(r, needs(rcs))
}

// openNamed opens the named secrets of the run; a name the hub sent no
// sealed value for is an error that says where to enter it.
func openNamed(r *proto.Run, want []string) (map[string]string, error) {
	if len(want) == 0 {
		return nil, nil
	}
	var missing []string
	for _, n := range want {
		if r.Secrets[n] == "" {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing run secret %s: not set for this runner. Enter it under the project's Run secrets (a runner paired later needs it entered again)", strings.Join(missing, ", "))
	}
	pub, priv, err := loadKey()
	if err != nil {
		return nil, fmt.Errorf("run secrets need the runner key: %w", err)
	}
	vals := make(map[string]string, len(want))
	for _, n := range want {
		blob, derr := base64.StdEncoding.DecodeString(r.Secrets[n])
		if derr != nil {
			return nil, fmt.Errorf("run secret %s is damaged: enter it again on the hub", n)
		}
		plain, oerr := sealbox.Open(pub, priv, blob)
		if oerr != nil {
			return nil, fmt.Errorf("run secret %s cannot be opened with this runner's key: enter it again on the hub", n)
		}
		vals[n] = string(plain)
	}
	return vals, nil
}

// secretEnv is NAME=value for the secrets one recipe needs (its hooks get
// only those), or for every opened secret when rc is nil (the agent).
func secretEnv(vals map[string]string, rc *Recipe) []string {
	var names []string
	if rc != nil {
		names = rc.Needs
	} else {
		for n := range vals {
			names = append(names, n)
		}
		sort.Strings(names)
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if v, ok := vals[n]; ok {
			out = append(out, n+"="+v)
		}
	}
	return out
}
