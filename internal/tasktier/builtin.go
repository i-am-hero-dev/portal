package tasktier

// Builtin returns the built-in set: only the initial copy a new user's own
// set is made from (the set itself is never in force). It is plain data on
// purpose, so the owner can reshape it in one place and nothing else in the
// code depends on a tier name. It returns a fresh copy each call: edits to a
// user's set must never reach the next new user.
func Builtin() Set {
	return Set{
		{
			Name:        "fix",
			Describe:    "A fix of existing behaviour, small visual fixes included: the code already meant to do this and does not.",
			Automerge:   true,
			NoArchitect: true,
		},
		{
			Name:        "addition",
			Describe:    "Something new inside what exists: it fits the current structure and changes no contract.",
			Automerge:   true,
			NoArchitect: true,
		},
		{
			Name:     "multi",
			Describe: "Several parts that fit no single tier: it should be split into subtasks, each with one tier.",
			Split:    true,
		},
		{
			Name:     "security",
			Describe: "A security fix of any size.",
		},
		{
			Name:     "infra",
			Describe: "Deploy, CI, Docker and compose, Redis or Mongo configuration, runner images.",
			Paths:    []string{".github/**", "deploy/**", "**/Dockerfile*", "**/docker-compose*.y*ml", "**/compose*.y*ml"},
		},
		{
			Name:     "runtime",
			Describe: "The runner, hooks, agent runs and the MCP machinery.",
		},
		{
			Name:        "contract",
			Describe:    "A data or API contract change: a migration, a proto or OpenAPI file, a stored format. Needs a person.",
			Paths:       []string{"**/migrations/**", "**/*.proto", "**/openapi*.{yaml,yml,json}"},
			PersonCheck: true,
		},
	}
}
