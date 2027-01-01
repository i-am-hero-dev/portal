package model

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ProfilePath is where a repo names the roles of its app, read at the commit that is
// walked:
//
//	roles:
//	  - name: owner
//	    login: /demo             # a POST to this path of the throwaway app signs the role in
//	  - name: member
//	    login: /demo?as=member
//
// It holds no secret: the accounts are those of the demo seed.
const ProfilePath = ".iamhero/qa.yaml"

const (
	maxProfile = 8 << 10
	maxRoles   = 10
)

// ErrProfile: the file cannot be used.
var ErrProfile = errors.New(ProfilePath + " cannot be used")

var (
	roleName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	// a path of the app itself, never another host
	loginPath = regexp.MustCompile(`^/([A-Za-z0-9._~%&=?+-][A-Za-z0-9._~%&=?+/-]*)?$`)
)

// Role is one kind of user of the app, with its account in the demo seed.
type Role struct {
	Name  string `bson:"name"  json:"name"  yaml:"name"`
	Login string `bson:"login" json:"login" yaml:"login"`
}

// ParseProfile reads the file strictly. A role without an account is an error too: a
// round that leaves it out would pass what nobody looked at.
func ParseProfile(body []byte) ([]Role, error) {
	if len(body) > maxProfile {
		return nil, fmt.Errorf("%w: it is larger than %d KB", ErrProfile, maxProfile>>10)
	}
	var doc struct {
		Roles []Role `yaml:"roles"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(body))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %w", ErrProfile, err)
	}
	if len(doc.Roles) == 0 || len(doc.Roles) > maxRoles {
		return nil, fmt.Errorf("%w: it needs 1 to %d roles", ErrProfile, maxRoles)
	}
	for i, r := range doc.Roles {
		switch {
		case !roleName.MatchString(r.Name):
			return nil, fmt.Errorf("%w: the name of role %d must be a short lower case word", ErrProfile, i+1)
		case slices.ContainsFunc(doc.Roles[:i], func(o Role) bool { return o.Name == r.Name }):
			return nil, fmt.Errorf("%w: the role %s is there twice", ErrProfile, r.Name)
		case strings.TrimSpace(r.Login) == "":
			return nil, fmt.Errorf("%w: the role %s has no account", ErrProfile, r.Name)
		case !loginPath.MatchString(r.Login):
			return nil, fmt.Errorf("%w: the login of %s must be a path of the app, such as /demo", ErrProfile, r.Name)
		}
	}
	return doc.Roles, nil
}
