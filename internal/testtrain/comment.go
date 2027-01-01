package testtrain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxLine = 130 // bytes of one line of output, or of a name, in a comment
	tail    = 15  // lines of the end of the output when no test is named
)

// comment is what the task says about the end of a job.
func comment(j *Job, link string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Tests %s %s** at `%s`", j.Kind, words(j), j.SHA[:min(8, len(j.SHA))])
	if j.StartedAt != nil && j.EndedAt != nil && j.State != Broken {
		fmt.Fprintf(&b, ", %s", j.EndedAt.Sub(*j.StartedAt).Round(time.Second))
		if j.RunnerName != "" {
			fmt.Fprintf(&b, " on %s", code(j.RunnerName))
		}
	}
	fmt.Fprintf(&b, ". [Output](%s)", link)
	if j.Reason != "" {
		b.WriteString("\n\nWhy: " + code(j.Reason))
	}
	switch j.State {
	case Broken:
		b.WriteString("\n\nThis says nothing about the change, so the task stays where it is. No review starts by itself: hand the same commit over again to run these tests once more, or start the review by hand.")
	case Failed:
		failed(&b, j.Log)
		b.WriteString("\n\nHand the task over again when it is fixed. The same commit may be handed over again: only what did not pass runs once more.")
	}
	return b.String()
}

func words(j *Job) string {
	switch j.State {
	case Passed:
		return "passed"
	case Failed:
		return "failed"
	}
	return "could not run"
}

func failed(b *strings.Builder, log string) {
	fs, more := failures(log)
	for _, f := range fs {
		b.WriteString("\n\n- " + code(f.Name))
		if len(f.Lines) > 0 {
			b.WriteString("\n\n" + block(f.Lines, "  "))
		}
	}
	if more > 0 {
		fmt.Fprintf(b, "\n\nand %d more.", more)
	}
	if len(fs) > 0 {
		return
	}
	lines := strings.Split(strings.TrimSpace(ansi.ReplaceAllString(log, "")), "\n")
	b.WriteString("\n\nThe output names no failed test. Its end:\n\n" + block(lines[max(0, len(lines)-tail):], ""))
}

// code is s as inline code: a backtick in it would end that.
func code(s string) string {
	return "`" + strings.ReplaceAll(short(strings.Join(strings.Fields(s), " ")), "`", "'") + "`"
}

// block is the lines as a code block. Three backticks in a row would end it, so output
// that has them gets quotes there: it cannot leave the block and become markdown.
func block(lines []string, indent string) string {
	fence := indent + "```"
	var b strings.Builder
	b.WriteString(fence)
	for _, l := range lines {
		b.WriteString("\n" + indent + short(strings.ReplaceAll(strings.TrimRight(l, "\r"), "```", "'''")))
	}
	b.WriteString("\n" + fence)
	return b.String()
}

func short(s string) string {
	if len(s) <= maxLine {
		return s
	}
	cut := maxLine
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
