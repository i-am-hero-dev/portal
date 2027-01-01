package prpolicy

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// CIPath is where a repo says that its checks start by a label. It is a file of its
// own because a server that does not know a key of Path merges nothing at all.
const CIPath = ".iamhero/ci.yaml"

// CI is what that file says; the zero value is a repo whose checks start by themselves.
//
//	label: ci       # iamhero puts it on a pull request after the ok on its last commit
//	check: build    # the check that this label starts; nothing merges without it
type CI struct {
	Label string
	Check string
}

// ByLabel: the checks start by a label.
func (c CI) ByLabel() bool { return c.Label != "" }

// GitHub's limits.
const (
	maxLabel = 50
	maxCheck = 100
)

// CIError says why the file cannot be used. It is an ErrUnusable that names this file.
type CIError struct{ Why error }

func (e *CIError) Error() string {
	return CIPath + " on the default branch cannot be used: " + e.Why.Error()
}

func (e *CIError) Unwrap() error { return e.Why }

// Is makes it an ErrUnusable.
func (e *CIError) Is(target error) bool { return target == ErrUnusable }

// ParseCI reads the file as strictly as Parse. Both settings are needed.
func ParseCI(body []byte) (CI, error) {
	var c CI
	if len(body) > maxBytes {
		return c, &CIError{fmt.Errorf("it is larger than %d KB", maxBytes>>10)}
	}
	var doc map[string]yaml.Node
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return c, &CIError{err}
	}
	for key := range doc {
		value := doc[key]
		if key != "label" && key != "check" {
			return CI{}, &CIError{fmt.Errorf("%s is not a setting (allowed: label, check)", key)}
		}
		if value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
			return CI{}, &CIError{fmt.Errorf("line %d: %s must be a name", value.Line, key)}
		}
	}
	c = CI{Label: doc["label"].Value, Check: doc["check"].Value}
	if !validName(c.Label, maxLabel) || strings.Contains(c.Label, ",") || !validName(c.Check, maxCheck) {
		return CI{}, &CIError{errors.New("label and check are both needed, each a name on one line")}
	}
	return c, nil
}

func validName(s string, most int) bool {
	return s != "" && strings.TrimSpace(s) == s && utf8.RuneCountInString(s) <= most && !strings.ContainsAny(s, "\r\n\x00")
}
