// Package model holds run secrets (HERO-166): named values a project's runs
// need (a test API key), sealed per runner. The hub keeps only sealed blobs.
package model

import (
	"regexp"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// nameRe is the shape of a secret name: an environment variable name that
// starts with a capital letter. The same rule is applied by the hub (on
// entry), and by the runner (on a recipe's `needs`).
var nameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// MaxValueBytes caps one value; keys and tokens are far shorter.
const MaxValueBytes = 4096

// reserved are names that change how a process starts rather than carry a
// secret: a recipe must not be able to ask for them, whatever the owner
// typed. Prefixes follow the loader and iamhero's own variables.
var (
	reservedNames    = map[string]bool{"PATH": true, "HOME": true, "SHELL": true, "USER": true, "TMPDIR": true, "IFS": true}
	reservedPrefixes = []string{"IAMHERO_", "LD_", "DYLD_"}
)

// ValidName reports why name cannot be a secret name ("" = it can).
func ValidName(name string) string {
	if !nameRe.MatchString(name) {
		return "a name starts with a capital letter and has only capitals, digits and _ (up to 64 characters), like STRIPE_TEST_KEY"
	}
	if reservedNames[name] {
		return name + " is an environment variable the system uses; pick another name"
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(name, p) {
			return "names starting with " + p + " are reserved"
		}
	}
	return ""
}

// CheckName is ValidName as a validation error.
func CheckName(name string) error {
	if why := ValidName(name); why != "" {
		return errx.Validation(why)
	}
	return nil
}

// Sealed is the value sealed for one runner.
type Sealed struct {
	RunnerID bson.ObjectID `bson:"runnerID"`
	// KeyFP is the fingerprint of the public key it was sealed for: when the
	// runner's key changes, the blob stops counting as set.
	KeyFP string `bson:"keyFP"`
	Blob  []byte `bson:"blob"`
}

// Secret is one named secret of a project, as one person entered it for their
// own runners: in a shared tenant every member has their own. A record without
// an owner is of the person whose tenant it is. There is no plaintext field: the
// value is gone from the hub once it is sealed.
type Secret struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	OwnerID   string        `bson:"ownerID,omitempty"`
	ProjectID bson.ObjectID `bson:"projectID"`
	Name      string        `bson:"name"`
	Sealed    []Sealed      `bson:"sealed"`
	UpdatedAt time.Time     `bson:"updatedAt"`
}

// For returns the blob sealed for the runner under the given key
// fingerprint; ok is false when there is none (never sealed for it, or
// sealed for an older key).
func (s *Secret) For(runnerID bson.ObjectID, keyFP string) (blob []byte, ok bool) {
	for i := range s.Sealed {
		if s.Sealed[i].RunnerID == runnerID && s.Sealed[i].KeyFP == keyFP {
			return s.Sealed[i].Blob, true
		}
	}
	return nil, false
}
