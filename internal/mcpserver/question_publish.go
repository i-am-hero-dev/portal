package mcpserver

import (
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// PublishIn is the version of a library that a yes to a question publishes.
type PublishIn struct {
	Repo    string `json:"repo" jsonschema:"the library, owner/name"`
	Version string `json:"version" jsonschema:"the new version, such as v1.2.3; its section is in the changelog on that commit"`
	SHA     string `json:"sha" jsonschema:"the full id (40 characters) of the commit on its main that has an ok review on this task"`
}

func (p *PublishIn) model() *taskmodel.Publish {
	if p == nil {
		return nil
	}
	return &taskmodel.Publish{Repo: strings.ToLower(strings.TrimSpace(p.Repo)), Version: strings.TrimSpace(p.Version), SHA: strings.ToLower(strings.TrimSpace(p.SHA))}
}
