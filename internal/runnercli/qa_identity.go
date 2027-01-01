package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"iamhero.dev/internal/browserwalk"
	"iamhero.dev/internal/runner/model"
)

// appIdentity is what the app says at browserwalk.IdentityPath.
type appIdentity struct{ commit, user, role string }

// checkIdentities lets a walk begin only when every role is signed in as an account of
// its own in the app that was built at sha. What is missing, there twice or different is
// an error that names the role: a walk of the wrong app would pass what nobody saw.
func checkIdentities(sha string, roles []model.QARole, said []browserwalk.SignedIn) error {
	if len(roles) == 0 {
		return errors.New("the round has no role")
	}
	if len(said) < len(roles) {
		for _, r := range roles {
			if !slices.ContainsFunc(said, func(s browserwalk.SignedIn) bool { return s.Role == r.Name }) {
				return fmt.Errorf("the role %s: the browser answered for %d of %d roles", r.Name, len(said), len(roles))
			}
		}
	}
	if len(said) != len(roles) {
		return fmt.Errorf("the browser answered for %d of %d roles", len(said), len(roles))
	}
	users := map[string]string{}
	for i, r := range roles {
		if said[i].Role != r.Name {
			return fmt.Errorf("the role %s: the browser answered for %q", r.Name, clip(said[i].Role, 40))
		}
		if said[i].Error != "" {
			return fmt.Errorf("the role %s could not sign in: %s", r.Name, clip(said[i].Error, 500))
		}
		id, err := parseIdentity(said[i].Identity)
		switch {
		case err != nil:
			return fmt.Errorf("the role %s: %s of the app cannot be used: %w", r.Name, browserwalk.IdentityPath, err)
		case id.commit != sha:
			return fmt.Errorf("the role %s: the app was built at %q and the round is about %s", r.Name, clip(id.commit, 60), sha)
		case id.role != r.Name:
			return fmt.Errorf("the role %s was signed in as the role %q", r.Name, clip(id.role, 40))
		case users[id.user] != "":
			return fmt.Errorf("the roles %s and %s are the same user of the app", users[id.user], r.Name)
		}
		users[id.user] = r.Name
	}
	return nil
}

// parseIdentity reads one JSON object with commit, user and role, each once. Go's own
// decoding would take the last of two values, and "Commit" for "commit".
func parseIdentity(body string) (appIdentity, error) {
	dec := json.NewDecoder(strings.NewReader(body))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return appIdentity{}, errors.New("it is no JSON object")
	}
	got := map[string]string{}
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return appIdentity{}, errors.New("it is no JSON object")
		}
		var v any
		if err = dec.Decode(&v); err != nil {
			return appIdentity{}, errors.New("it is no JSON object")
		}
		key, _ := k.(string)
		if key != "commit" && key != "user" && key != "role" {
			continue
		}
		if _, twice := got[key]; twice {
			return appIdentity{}, fmt.Errorf("%s is there twice", key)
		}
		text, ok := v.(string)
		if !ok {
			return appIdentity{}, fmt.Errorf("%s is no text", key)
		}
		got[key] = text
	}
	if _, err := dec.Token(); err != nil {
		return appIdentity{}, errors.New("it is no JSON object")
	}
	// Not dec.More(): it is false before a stray ] or }.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return appIdentity{}, errors.New("there is more than one JSON object")
	}
	for _, key := range []string{"commit", "user", "role"} {
		if strings.TrimSpace(got[key]) == "" {
			return appIdentity{}, fmt.Errorf("%s is missing", key)
		}
	}
	return appIdentity{commit: got["commit"], user: got["user"], role: got["role"]}, nil
}
