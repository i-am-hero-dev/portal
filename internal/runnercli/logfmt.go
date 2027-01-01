package runnercli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/i-am-hero-dev/agents/providers/claude/claudecli"
)

// Caps of one formatted event, in characters: the log is a glance at what
// the agent is doing, not a transcript (the session file has that).
const (
	maxTextChars   = 1500
	maxToolChars   = 240
	maxResultChars = 200
)

// formatEvent turns one stream-json event of an auto run into readable log
// lines ("" for events not worth a line). The agent's words, its tool calls
// and a one-line result of each: the agent's thinking, usage and system
// events are left out. Output of a sub-agent is indented.
func formatEvent(ev *claudecli.StreamEvent) string {
	indent := ""
	if ev.IsSubagent() {
		indent = "  "
	}
	var b strings.Builder
	line := func(s string) { b.WriteString(indent + s + "\n") }
	switch ev.Type {
	case "assistant":
		m := ev.AssistantMessage()
		if m == nil {
			return ""
		}
		for i := range m.Content {
			c := &m.Content[i]
			switch c.Type {
			case claudecli.BlockText:
				if t := strings.TrimSpace(c.Text); t != "" {
					line(clip(t, maxTextChars))
				}
			case claudecli.BlockToolUse:
				line("▸ " + c.Name + " " + clip(compactJSON(c.Input), maxToolChars))
			}
		}
	case "user":
		var m claudecli.AssistantMessage // a user message has the same content blocks
		if json.Unmarshal(ev.Message, &m) != nil {
			return "" // a plain-string prompt, not tool results
		}
		for i := range m.Content {
			c := &m.Content[i]
			if c.Type == claudecli.BlockToolResult {
				mark := "  ◂ "
				if c.IsError {
					mark = "  ◂ error: "
				}
				line(mark + clip(firstLine(toolResultText(c.Content)), maxResultChars))
			}
		}
	case "result":
		if ev.IsError {
			line("✗ finished with an error: " + clip(firstLine(ev.Result), maxResultChars))
		} else {
			line("✓ finished: " + clip(firstLine(ev.Result), maxResultChars))
		}
	}
	return b.String()
}

// toolResultText reads a tool_result's content: a string or text blocks.
func toolResultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type, Text string
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, " ")
}

// compactJSON writes a tool input on one line without HTML escaping, so a
// value reads (and masks) the way the agent wrote it.
func compactJSON(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return strings.TrimSpace(string(raw))
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSpace(b.String())
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	line, rest, more := strings.Cut(s, "\n")
	if more && strings.TrimSpace(rest) != "" {
		return strings.TrimSpace(line) + " …"
	}
	return strings.TrimSpace(line)
}

// clip cuts s to n characters (never inside one) and marks the cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

var (
	ansiRe     = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	blankRunRe = regexp.MustCompile(`\n{3,}`)
)

// cleanScreen prepares a `hc read` screen for the log: escape sequences out,
// the padding that right-aligns a status on each line out, runs of blank
// lines folded to one.
func cleanScreen(s string) string {
	s = ansiRe.ReplaceAllString(s, "")
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")
	for i, l := range lines {
		// A status right-aligned by padding ("path        [21:31:28]") keeps
		// its text but loses the run of spaces between.
		if j := strings.Index(l, "      "); j >= 0 {
			l = strings.TrimRight(l[:j], " ") + "  " + strings.TrimLeft(l[j:], " ")
		}
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimSpace(blankRunRe.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}
