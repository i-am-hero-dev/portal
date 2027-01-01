package mcpserver

import (
	"regexp"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// Whoever makes a model, and the other names it goes by.
const (
	makerClaude = "claude"
	makerGPT    = "gpt"
)

// claudeLines are the Claude models; each name alone also means Claude.
var claudeLines = []string{"opus", "sonnet", "haiku", "fable"}

// openAISeries finds the names o3 and o4-mini, which say no maker.
var openAISeries = regexp.MustCompile(`\bo\d`)

// modelVersion finds the version after a name: "Opus 5.6", "claude-opus-5-6",
// "claude-3-5-sonnet", "GPT-6". A date such as 20260101 is not one.
var modelVersion = regexp.MustCompile(`(?:claude|opus|sonnet|haiku|fable|gpt|codex)[ .-]*(\d{1,2})(?:[.-](\d{1,2}))?\b`)

// modelID is what a written name says about a model. An empty field was not said.
type modelID struct {
	maker, line, version string
	plain                string // the name without case and punctuation
}

// readModel reads the usual ways to write a model: its id, its name, the short
// name, the name of its tool.
func readModel(name string) modelID {
	low := strings.ToLower(name)
	id := modelID{plain: strings.Join(strings.FieldsFunc(low, func(r rune) bool { return strings.ContainsRune(" .-_:/()[]", r) }), "")}
	for _, line := range claudeLines {
		if strings.Contains(low, line) {
			id.maker, id.line = makerClaude, line
			break
		}
	}
	switch {
	case id.maker != "":
	case strings.Contains(low, makerClaude), strings.Contains(low, "anthropic"):
		id.maker = makerClaude
	case strings.Contains(low, makerGPT), strings.Contains(low, "codex"), strings.Contains(low, "openai"), openAISeries.MatchString(low):
		id.maker = makerGPT
	}
	if m := modelVersion.FindStringSubmatch(low); m != nil {
		id.version = m[1]
		if m[2] != "" {
			id.version += "." + m[2]
		}
	}
	return id
}

// sameModel reports whether two names may mean one model: "Claude Opus 5.6",
// "Opus 5.6" and "claude-opus-5-6" do, and so do "Claude" and "Claude Opus",
// where one name says less. Only names that contradict each other are two models.
func sameModel(a, b string) bool {
	x, y := readModel(a), readModel(b)
	if x.maker == "" && y.maker == "" {
		return strings.Contains(x.plain, y.plain) || strings.Contains(y.plain, x.plain)
	}
	return x.maker == y.maker && agrees(x.line, y.line) && (agrees(x.version, y.version) ||
		strings.HasPrefix(x.version, y.version+".") || strings.HasPrefix(y.version, x.version+"."))
}

// agrees reports whether two parts of a name do not contradict each other.
func agrees(a, b string) bool { return a == "" || b == "" || a == b }

// unclearOrder reports whether two comments have the same time and only one of
// them agrees: nothing tells whether the other one came before it or took it back.
func unclearOrder(a, b *taskmodel.Comment) bool {
	return a.CreatedAt.Equal(b.CreatedAt) && a.Agrees() != b.Agrees()
}

// later is the comment written last: the answer to the other one.
func later(a, b *taskmodel.Comment) *taskmodel.Comment {
	if b.CreatedAt.Before(a.CreatedAt) {
		return a
	}
	return b
}
