package prpolicy

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// WorkflowDir is where GitHub looks for the workflows of a repo.
const WorkflowDir = ".github/workflows/"

// Workflow is what a workflow file says of the checks of a pull request.
type Workflow struct {
	// Labeled: a label that is put on a pull request starts it.
	Labeled bool
	jobs    []string // the names of its jobs, as GitHub names their checks
}

// Gives: one of its jobs can be the check. GitHub adds " (values)" to the name of a job with
// a matrix, and " / inner job" to that of one that calls another workflow.
func (w *Workflow) Gives(check string) bool {
	return slices.ContainsFunc(w.jobs, func(job string) bool {
		return job == check || strings.HasPrefix(check, job+" (") || strings.HasPrefix(check, job+" / ")
	})
}

// MayGive: Gives, or the name of a job has an expression that can become the check's name.
// When it is not clear where an expression ends, the job may give any name.
func (w *Workflow) MayGive(check string) bool {
	return w.Gives(check) || slices.ContainsFunc(w.jobs, func(job string) bool {
		fixed, clear := outsideExpressions(job)
		if !clear {
			return true
		}
		if len(fixed) == 1 {
			return false
		}
		for i := range fixed {
			fixed[i] = regexp.QuoteMeta(fixed[i])
		}
		can, err := regexp.Compile("^" + strings.Join(fixed, ".*") + "( [(/] ?.*)?$")
		return err != nil || can.MatchString(check)
	})
}

// ParseWorkflow reads only what is asked here. GitHub checks the rest.
func ParseWorkflow(body []byte) (*Workflow, error) {
	var doc struct {
		On   any `yaml:"on"`
		Jobs map[string]struct {
			Name string `yaml:"name"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("read the workflow: %w", err)
	}
	if doc.On == nil || len(doc.Jobs) == 0 {
		return nil, errors.New("the workflow has no events or no jobs")
	}
	w := &Workflow{Labeled: startsByLabel(doc.On)}
	for id, job := range doc.Jobs {
		if job.Name == "" {
			job.Name = id
		}
		w.jobs = append(w.jobs, job.Name)
	}
	return w, nil
}

// startsByLabel: without types an event of a pull request does not start by a label.
func startsByLabel(on any) bool {
	events, _ := on.(map[string]any)
	event, _ := events["pull_request"].(map[string]any)
	switch types := event["types"].(type) {
	case string:
		return types == "labeled"
	case []any:
		return slices.Contains(types, any("labeled"))
	}
	return false
}

// outsideExpressions splits a job name at what GitHub replaces when it runs: ${{ ... }},
// which may span lines and may hold quoted strings with "}}" in them ('' is a quote inside
// one). clear is false when an expression or a string does not end.
func outsideExpressions(name string) (fixed []string, clear bool) {
	rest := name
	for {
		start := strings.Index(rest, "${{")
		if start < 0 {
			return append(fixed, rest), true
		}
		fixed = append(fixed, rest[:start])
		end, ok := expressionEnd(rest[start+3:])
		if !ok {
			return nil, false
		}
		rest = rest[start+3+end:]
	}
}

// expressionEnd is where the expression that body begins with ends, just after its "}}".
func expressionEnd(body string) (int, bool) {
	for i := 0; i < len(body); i++ {
		switch {
		case body[i] == '\'':
			j := i + 1
			for ; j < len(body); j++ {
				if body[j] == '\'' {
					if j+1 < len(body) && body[j+1] == '\'' {
						j++ // an escaped quote
						continue
					}
					break
				}
			}
			if j >= len(body) {
				return 0, false
			}
			i = j
		case strings.HasPrefix(body[i:], "}}"):
			return i + 2, true
		}
	}
	return 0, false
}
