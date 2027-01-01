package taskkey

import (
	"regexp"
	"strings"
)

// A project key is what project/model.GenerateKey makes: 1 to 10 capital
// letters (a name with one letter gives a 1-letter key). When the key is
// taken in the tenant, a number from 2 to 100 is appended (HERO2 to HERO100),
// and as a last resort the letter X (HEROX, which for a 10-letter base is 11
// letters). A task number is the project's counter, from 1, never with a
// leading zero. project/model.KeyCandidates lists every generated key; the
// tests run them all through these patterns.
//
// Every place that checks a key before it goes into a path, a URL, a prompt
// or a log line uses these patterns, so a shape that generation can produce is
// never refused by one caller and accepted by another.
const (
	projectKeyPattern = `[A-Z]{1,10}(?:[2-9]|[1-9][0-9]|100|X)?`
	taskNumberPattern = `[1-9][0-9]{0,8}`
)

var (
	projectKeyRe = regexp.MustCompile(`^` + projectKeyPattern + `$`)
	taskKeyRe    = regexp.MustCompile(`^` + projectKeyPattern + `-` + taskNumberPattern + `$`)
)

// ValidProject reports whether s has the shape of a project key ("HERO",
// "A", "HERO12"). Upper case only; use Normalize for text a person typed.
func ValidProject(s string) bool { return projectKeyRe.MatchString(s) }

// Valid reports whether s has the shape of a task key ("HERO-12",
// "A-1", "ABCDEFGHIJ10-7"). Upper case only: keys are stored upper case, and
// a caller that accepts typed input upper-cases it first (see Normalize).
func Valid(s string) bool { return taskKeyRe.MatchString(s) }

// Normalize upper-cases text a person typed and reports whether the result
// is a task key. The returned key is only meaningful when ok is true.
func Normalize(s string) (key string, ok bool) {
	key = strings.ToUpper(strings.TrimSpace(s))
	return key, Valid(key)
}
