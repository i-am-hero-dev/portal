package proto

// PathVerifyTemplates returns the tenant's verify templates (HERO-285): the
// built-in ones, replaced by the owner's own of the same name.
const PathVerifyTemplates = APIPrefix + "verify-templates"

// VerifyTemplate is a named set of verify commands and the container image
// they run in. Version grows with every change, so a run's log can say
// which one it used ("go@v3").
type VerifyTemplate struct {
	Name     string   `json:"name"`
	Version  int      `json:"version"`
	Image    string   `json:"image"`
	Commands []string `json:"commands"`
	// Own is true for a template the owner saved (not a built-in).
	Own bool `json:"own,omitempty"`
	// Level is where the template comes from (HERO-286): shared (iamhero's
	// built-ins, edited by nobody but us), private (the owner's) or project
	// (the owner's, for one project's tasks). Same name: project wins over
	// private, private over shared.
	Level string `json:"level,omitempty"`
	// Project is the project key of a project template.
	Project string `json:"project,omitempty"`
	// Secrets (run secret names) and Hosts (network allow-list entries,
	// "host", "*.domain", optional ":port") are what the agent of a run with
	// this template gets (HERO-286). Names only: values stay in the
	// project's run secrets.
	Secrets []string `json:"secrets,omitempty"`
	Hosts   []string `json:"hosts,omitempty"`
}

// Template levels.
const (
	LevelShared  = "shared"
	LevelPrivate = "private"
	LevelProject = "project"
)

// VerifyTemplatesRequest names the run's project (HERO-286), so its
// project templates are merged in.
type VerifyTemplatesRequest struct {
	Project string `json:"project,omitempty"`
}

// VerifyTemplates is the reply of PathVerifyTemplates.
type VerifyTemplates struct {
	Templates []VerifyTemplate `json:"templates"`
}

// BuiltinVerifyTemplates are the templates every tenant starts with. The
// hub serves them; a runner keeps them as the last fallback when it has
// neither the hub nor a cached copy.
func BuiltinVerifyTemplates() []VerifyTemplate {
	out := sharedTemplates()
	for i := range out {
		out[i].Level = LevelShared
	}
	return out
}

func sharedTemplates() []VerifyTemplate {
	return []VerifyTemplate{
		{Name: "go", Version: 1, Image: "iamhero/verify-go:1", Commands: []string{"go build ./...", "go vet ./...", "go test -short -count=1 ./..."}},
		{Name: "node", Version: 1, Image: "node:22-bookworm-slim", Commands: []string{"npm test --if-present"}},
		{Name: "python", Version: 1, Image: "python:3.12-slim", Commands: []string{"python -m pytest -q"}},
	}
}

// MergeVerifyTemplates puts own templates over the built-ins by name.
func MergeVerifyTemplates(own []VerifyTemplate) []VerifyTemplate {
	out := BuiltinVerifyTemplates()
	for i := range own {
		o := own[i]
		o.Own = true
		if o.Level == "" {
			o.Level = LevelPrivate
		}
		replaced := false
		for i := range out {
			if out[i].Name == o.Name {
				out[i], replaced = o, true
			}
		}
		if !replaced {
			out = append(out, o)
		}
	}
	return out
}
