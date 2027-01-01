package task

import (
	"net/url"
	"strings"
)

// CleanRef strips a pasted web link down to the task id or key it points at.
// Input that is not a /tasks/ or /t/ link comes back trimmed but unchanged.
func CleanRef(in string) string {
	ref := strings.TrimSpace(in)
	path := ref
	if strings.Contains(ref, "://") {
		u, err := url.Parse(ref)
		if err != nil {
			return ref
		}
		path = u.Path
	}
	for _, prefix := range []string{"/tasks/", "/t/"} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			// /tasks/<id>/runs and similar sub-pages still name the same task.
			seg, _, _ := strings.Cut(rest, "/")
			return seg
		}
	}
	return ref
}
