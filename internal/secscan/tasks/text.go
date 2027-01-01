package tasks

import (
	"fmt"
	"strings"
	"unicode"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/modelread"
	"iamhero.dev/internal/secscan/rules"
	taskmodel "iamhero.dev/internal/task/model"
)

// maxTitle is the most a task title may have.
const maxTitle = 200

// Priority is high for a secret, medium for every other rule.
func Priority(f *model.Finding) string {
	if f.Rule == rules.Secret {
		return taskmodel.PriorityHigh
	}
	return taskmodel.PriorityMedium
}

// Title names the rule and the place. The path is the stored one, with any secret in it
// hidden already.
func Title(f *model.Finding) string {
	t := []rune(fmt.Sprintf("Security scan: %s in %s:%d", says(f), plain(f.Path), f.Line))
	return string(t[:min(maxTitle, len(t))])
}

// Text says what the scan found and where, never the text of the line.
func Text(f *model.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The security scan found **%s**.\n\n", says(f))
	fmt.Fprintf(&b, "- repo: `%s`\n- commit: `%s`\n- file: `%s`, line %d\n- [open it on GitHub](%s)\n\n",
		plain(f.Repo), f.SHA[:min(8, len(f.SHA))], plain(f.Path), f.Line, f.LineURL())
	if f.Note != "" {
		fmt.Fprintf(&b, "A model (%s) read the commit and says: `%s`\n\n", plain(f.Model), plain(f.Note))
	}
	b.WriteString("A rule or a model can be wrong: somebody has to look at the line and judge it before anything is fixed or revoked. ")
	b.WriteString("The text of the line is not copied here, nor anywhere else in iamhero, so a secret in it goes no further.")
	return b.String()
}

// says is what was found, in words: a kind that a model names, or a fixed rule.
func says(f *model.Finding) string {
	if kind := modelread.Says(f.Rule); kind != "" {
		return kind
	}
	return rules.Says(f.Rule)
}

// plain keeps a name or a sentence inside its code span: a file name can hold backticks and
// line breaks or characters that turn the text around, a model repeats what it read, and a
// crafted one must not add text or links to a task that agents read.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '`' || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return '?'
		}
		return r
	}, s)
}

// Outcome is what the task of a finding says about its commit: never the path or the line.
func Outcome(fd *model.Finding) string {
	commit := fmt.Sprintf("commit `%.8s`", fd.SHA)
	switch fd.Hold {
	case model.Held:
		hold := ""
		if fd.HoldID != nil {
			hold = " (hold `" + fd.HoldID.Hex() + "`)"
		}
		return "Security scan: " + commit + " was put on hold" + hold + ". It does not ship until somebody clears the hold. The Release card of the project shows how the hold stands now."
	case model.HoldLive:
		return "Security scan: production has " + commit + " already, so the secret has to be treated as out. Nothing is held."
	default:
		return "Security scan: iamhero does not know whether " + commit + " is live, and holds nothing."
	}
}
