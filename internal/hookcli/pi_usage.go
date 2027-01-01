package hookcli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"iamhero.dev/internal/agentevent/model"
)

// piUnknownModel names tokens whose model Pi does not record. It has no price,
// so the sum says it is a lower bound instead of guessing.
const piUnknownModel = "unknown"

// piLine is one line of a Pi session file, without its text.
type piLine struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	// ParentSession is set in the first line of a fork.
	ParentSession string `json:"parentSession"`
	// ModelID is the model a model_change line switches to.
	ModelID string `json:"modelId"`
	// Model and Usage are the ones of a usage line; summaries have Usage only.
	Model string   `json:"model"`
	Usage *piUsage `json:"usage"`
	// FromHook: an extension wrote the summary, with a model of its own choice.
	FromHook bool `json:"fromHook"`
	Message  struct {
		Role  string   `json:"role"`
		Model string   `json:"model"`
		Usage *piUsage `json:"usage"`
	} `json:"message"`
}

// piUsage are the counts Pi stores. CacheWrite1h is a part of CacheWrite;
// reasoning tokens are a part of Output.
type piUsage struct {
	Input        int64 `json:"input"`
	Output       int64 `json:"output"`
	CacheRead    int64 `json:"cacheRead"`
	CacheWrite   int64 `json:"cacheWrite"`
	CacheWrite1h int64 `json:"cacheWrite1h"`
}

// piUsageOf reads the token use of one Pi session: every place Pi itself adds
// up for its session total (answers, summaries, tool results of tools that
// called a model, usage lines). It returns nil when the file is not the file
// of that session. Only numbers, times and model names are kept.
//
// Requests are never matched by the provider's response id: local model
// servers start those again from 1. Pi writes each request once.
func piUsageOf(path, sessionID string) []model.UsageInput {
	f, err := os.Open(path) //nolint:gosec // the session file Pi named
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }() // read-only file
	r := bufio.NewReaderSize(f, 1<<20)
	var out []model.UsageInput
	forkedAt, current := "", ""
	for first := true; ; first = false {
		raw, err := r.ReadBytes('\n')
		if err != nil {
			return out // the end, or a half-written last line
		}
		// Most of a big file is tool output: skip it without decoding.
		if !first && !bytes.Contains(raw, []byte(`"usage"`)) && !bytes.Contains(raw, []byte(`"model_change"`)) {
			continue
		}
		var l piLine
		bad := json.Unmarshal(raw, &l) != nil
		if first {
			if bad || l.Type != "session" || l.ID != sessionID {
				return nil
			}
			if l.ParentSession != "" {
				forkedAt = l.Timestamp
			}
			continue
		}
		if bad {
			continue
		}
		used, name := l.source(&current)
		// A fork starts with a copy of its parent's lines: those requests are
		// the parent's. Both times are ISO 8601 in UTC, text order is time order.
		if used == nil || l.Timestamp < forkedAt || *used == (piUsage{}) {
			continue
		}
		long := min(used.CacheWrite1h, used.CacheWrite)
		out = append(out, model.UsageInput{
			At: l.Timestamp, Model: name, In: used.Input, Out: used.Output,
			CacheRead: used.CacheRead, Cache5m: used.CacheWrite - long, Cache1h: long,
		})
	}
}

// source is the usage of a line and the model it belongs to. current is the
// model the session runs on, which also writes Pi's own summaries.
func (l *piLine) source(current *string) (used *piUsage, name string) {
	switch l.Type {
	case "model_change":
		*current = l.ModelID
		return nil, ""
	case "usage":
		used, name = l.Usage, l.Model
	case "compaction", "branch_summary":
		used = l.Usage
		if !l.FromHook {
			name = *current
		}
	case "message":
		used = l.Message.Usage
		if l.Message.Role == "assistant" {
			name = l.Message.Model
			*current = name
		}
	}
	if name == "" {
		name = piUnknownModel
	}
	return used, name
}

// piUsageBody is the upload of a Pi session: its tokens, no conversation. The
// id and the mark come first: the hub reads no further before it answers.
type piUsageBody struct {
	SessionID string             `json:"session_id"`
	UsageOnly bool               `json:"usage_only"`
	Cwd       string             `json:"cwd,omitempty"`
	Remote    string             `json:"git_remote,omitempty"`
	Branch    string             `json:"git_branch,omitempty"`
	Usage     []model.UsageInput `json:"usage"`
	Dropped   int                `json:"usage_dropped"`
}

// buildPiBody is the request body of a Pi session, nil when it used nothing.
func buildPiBody(session, path, cwd, remote, branch string) []byte {
	usage := piUsageOf(path, strings.TrimPrefix(session, piSessionPrefix))
	if len(usage) == 0 {
		return nil
	}
	slices.SortStableFunc(usage, func(a, b model.UsageInput) int { return strings.Compare(a.At, b.At) })
	dropped := max(len(usage)-maxUsage, 0)
	body, err := marshalNoEscape(piUsageBody{
		SessionID: session, UsageOnly: true, Cwd: cwd, Remote: remote, Branch: branch,
		Usage: usage[dropped:], Dropped: dropped,
	})
	if err != nil {
		return nil
	}
	return body
}
