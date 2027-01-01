// Package taskkey finds task keys such as HERO-12 in free text: branch
// names, commit messages. It is the one definition shared by the
// git hooks routing (agentevent) and delivery tracking.
package taskkey

import (
	"regexp"
	"strings"
	"sync"
)

// patterns caches one compiled pattern per project key: a push calls Find
// once per commit, and a tenant has only a handful of projects.
var patterns sync.Map // project key (upper-case) -> *regexp.Regexp

func pattern(projectKey string) *regexp.Regexp {
	k := strings.ToUpper(projectKey)
	if re, ok := patterns.Load(k); ok {
		return re.(*regexp.Regexp)
	}
	re := regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])(` + regexp.QuoteMeta(k) + `-` + taskNumberPattern + `)(?:$|[^0-9])`)
	patterns.Store(k, re)
	return re
}

// Find returns the project's task keys in text, upper-cased, each once, in
// order of appearance. Only the project's own prefix counts, so "CVE-2024"
// in a message links nothing.
func Find(text, projectKey string) []string {
	if text == "" || projectKey == "" {
		return nil
	}
	re := pattern(projectKey)
	var out []string
	seen := map[string]bool{}
	// Neighbouring keys share a separator ("HERO-1,HERO-2"), so the next
	// scan starts right after the key, not after the separator.
	for rest := text; ; {
		loc := re.FindStringSubmatchIndex(rest)
		if loc == nil {
			return out
		}
		k := strings.ToUpper(rest[loc[2]:loc[3]])
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
		rest = rest[loc[3]:]
	}
}

// First returns the first key of the project in text, or "".
func First(text, projectKey string) string {
	if keys := Find(text, projectKey); len(keys) > 0 {
		return keys[0]
	}
	return ""
}

// Mask rewrites the project's keys in text, except keep, so that they no longer
// name a task: "DEMO-5" becomes "DEMO 5".
func Mask(text, projectKey, keep string) string {
	if projectKey == "" {
		return text
	}
	re := pattern(projectKey)
	var b strings.Builder
	for {
		loc := re.FindStringSubmatchIndex(text)
		if loc == nil {
			b.WriteString(text)
			return b.String()
		}
		key := text[loc[2]:loc[3]]
		b.WriteString(text[:loc[2]])
		if !strings.EqualFold(key, keep) {
			// A fold such as ſ for S is longer than the letter: find the dash in the match.
			dash := strings.LastIndexByte(key, '-')
			key = key[:dash] + " " + key[dash+1:]
		}
		b.WriteString(key)
		text = text[loc[3]:]
	}
}

// OfMessage returns the tasks whose work a commit is: the ones its title names, else
// the ones the rest of the message does. A title with a key says it all, and what the
// text below mentions is only mentioned.
func OfMessage(message, projectKey string) []string {
	title, rest, _ := strings.Cut(message, "\n")
	if keys := Find(title, projectKey); len(keys) > 0 {
		return keys
	}
	return Find(rest, projectKey)
}
