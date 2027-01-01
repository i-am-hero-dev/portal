package hookcli

import (
	"bufio"
	"errors"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
)

// reminderRE is context Claude Code injects into prompts; it is not what the
// person typed.
var reminderRE = regexp.MustCompile(`<system-reminder>[\s\S]*?</system-reminder>`)

// caps are the per-field limits of one transcript build; the builder retries
// with smaller ones when a huge session is near the body limit.
type caps struct{ text, input, inputString int }

var (
	capsFull   = caps{16 * 1024, 8 * 1024, 4 * 1024}
	capsMedium = caps{4 * 1024, 2 * 1024, 4 * 1024}
	capsSmall  = caps{1024, 512, 4 * 1024}
)

// blockText is the text of a message: a plain string or its text blocks,
// without injected reminders.
func blockText(content any) string {
	var parts []string
	switch c := content.(type) {
	case string:
		parts = []string{c}
	case []any:
		for _, b := range c {
			if m, ok := b.(map[string]any); ok && m["type"] == "text" {
				if s, ok := m["text"].(string); ok {
					parts = append(parts, s)
				}
			}
		}
	default:
		return ""
	}
	return strings.TrimSpace(reminderRE.ReplaceAllString(strings.Join(parts, "\n"), ""))
}

// readRecords reads a JSONL file; unparsable lines (a half-written last
// line) and non-objects are skipped, a missing file gives no records.
func readRecords(path string) []map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }() // read-only file
	var out []map[string]any
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if o, ok := decodeObject(line); ok {
				out = append(out, o)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return out
			}
			return out
		}
	}
}

// toolErrors maps tool_use_id to true for tool_result blocks that report an
// error; results arrive in later user messages.
func toolErrors(records []map[string]any) map[string]bool {
	errs := map[string]bool{}
	for _, o := range records {
		msg, _ := o["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			m, ok := b.(map[string]any)
			if ok && m["type"] == "tool_result" && m["is_error"] == true {
				if id, ok := m["tool_use_id"].(string); ok {
					errs[id] = true
				}
			}
		}
	}
	return errs
}

// mkTurn builds one turn; sidechain is set only for subagent turns.
func mkTurn(at, role string, side bool, kv map[string]any) map[string]any {
	t := map[string]any{"at": at, "role": role}
	for k, v := range kv {
		t[k] = v
	}
	if side {
		t["sidechain"] = true
	}
	return t
}

// turnsOf turns the records of one transcript file into turns, in file order:
// user prompts, assistant text, and tool calls with parameters. Tool outputs,
// thinking and system records are dropped (most of the file, may hold secrets).
func turnsOf(records []map[string]any, c caps) []map[string]any {
	errs := toolErrors(records)
	var turns []map[string]any
	for _, o := range records {
		ts, _ := o["timestamp"].(string)
		msg, ok := o["message"].(map[string]any)
		typ, _ := o["type"].(string)
		if ts == "" || !ok || (typ != "user" && typ != "assistant") || o["isMeta"] == true || o["isCompactSummary"] == true {
			continue
		}
		side := o["isSidechain"] == true
		content := msg["content"]
		switch msg["role"] {
		case "user":
			text := blockText(content)
			// Local command echoes and tool results are not prompts.
			if text == "" || strings.HasPrefix(text, "<local-command") {
				continue
			}
			turns = append(turns, mkTurn(ts, "user", side, map[string]any{"text": capString(text, c.text)}))
		case "assistant":
			if text := blockText(content); text != "" {
				turns = append(turns, mkTurn(ts, "assistant", side, map[string]any{"text": capString(text, c.text)}))
			}
			blocks, _ := content.([]any)
			for _, b := range blocks {
				if m, ok := b.(map[string]any); ok && m["type"] == "tool_use" {
					turns = append(turns, toolTurn(ts, side, m, errs, c))
				}
			}
		}
	}
	return turns
}

// toolTurn builds the turn of one tool_use block.
func toolTurn(ts string, side bool, m map[string]any, errs map[string]bool, c caps) map[string]any {
	var in any = map[string]any{}
	if v, ok := m["input"]; ok && v != nil {
		in = v
	}
	// cleanValue already redacted every string; running the regex over the
	// dumped JSON again would eat quotes and commas, so only cut it.
	raw, _ := marshalNoEscape(cleanValue(in, "", c.inputString)) // a decoded value always marshals
	inp := string(raw)
	if r := []rune(inp); len(r) > c.input {
		inp = string(r[:c.input]) + "…[truncated]"
	}
	name, _ := m["name"].(string)
	t := mkTurn(ts, "tool", side, map[string]any{"tool": name, "input": inp})
	if id, _ := m["id"].(string); errs[id] {
		t["error"] = true
	}
	return t
}

// sortTurns orders turns by timestamp; stable, ISO timestamps sort as text.
func sortTurns(turns []map[string]any) {
	sort.SliceStable(turns, func(i, j int) bool { return turns[i]["at"].(string) < turns[j]["at"].(string) })
}
