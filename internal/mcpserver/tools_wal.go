// Package mcpserver — tools_wal.go: the project WAL. A session reads the
// newest entries of its project before it starts and appends one after every
// finished lane, push, deploy or decision. Entries are append-only; a
// correction is a new entry.
package mcpserver

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// WAL is the project WAL the tools use; *wal/service.Service satisfies it.
type WAL = wal.Service

// WALAppendIn is the wal_append input.
type WALAppendIn struct {
	ProjectKey string   `json:"project_key" jsonschema:"the project key, e.g. HERO"`
	Title      string   `json:"title" jsonschema:"one line, up to 200 characters: what happened, with the task key if there is one"`
	Kind       string   `json:"kind,omitempty" jsonschema:"RESULT (finished and checked), DECISION (a choice with its reason), LIVE (now running on production) or NOTE (default)"`
	Body       string   `json:"body,omitempty" jsonschema:"markdown, up to 20000 characters: what was observed with [source: ...], decisions with why, negative results, open items"`
	TaskKeys   []string `json:"task_keys,omitempty" jsonschema:"task keys the entry is about, e.g. [\"HERO-12\"]; they become links"`
	Commits    []string `json:"commits,omitempty" jsonschema:"commit SHAs (7-40 hex) the entry is about"`
	SessionID  string   `json:"session_id,omitempty" jsonschema:"your own session id; the Stop hook looks for the entries of your session"`
}

// WALEntryView is one entry as the tools return it.
type WALEntryView struct {
	ID        string   `json:"id"`
	At        string   `json:"at"`
	Kind      string   `json:"kind"`
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	TaskKeys  []string `json:"task_keys,omitempty"`
	Commits   []string `json:"commits,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
	Author    string   `json:"author,omitempty"`
}

// WALAppendOut confirms the entry.
type WALAppendOut struct {
	Entry WALEntryView `json:"entry"`
	// Warning says that the entry holds something the owner will not see there.
	Warning string `json:"warning,omitempty"`
}

// ownerLine is a line of an entry that is meant for the owner.
var ownerLine = regexp.MustCompile(`(?mi)^[\s*_-]*owner[*_]*:`)

const ownerLineWarning = "the entry is stored, but the owner does not read the WAL. If its owner line waits for something from them, ask now with ask_owner on the task: " +
	"with owner_hands and its kind for a secret, an account, money or access. A question that is asked already needs nothing more"

// WALReadIn is the wal_read input.
type WALReadIn struct {
	ProjectKey string `json:"project_key" jsonschema:"the project key, e.g. HERO"`
	Limit      int    `json:"limit,omitempty" jsonschema:"1-100, default 10"`
	TaskKey    string `json:"task_key,omitempty" jsonschema:"only entries that name this task"`
	Kind       string `json:"kind,omitempty" jsonschema:"only RESULT, DECISION, LIVE or NOTE"`
	Query      string `json:"query,omitempty" jsonschema:"only entries whose title or body holds this text (case ignored)"`
	Before     string `json:"before,omitempty" jsonschema:"an entry id: only older entries (the next page)"`
	Since      string `json:"since,omitempty" jsonschema:"RFC3339 time: only entries written after it"`
	SessionID  string `json:"session_id,omitempty" jsonschema:"only entries written with this session id"`
}

// WALReadOut lists entries, newest first.
type WALReadOut struct {
	ProjectKey string         `json:"project_key"`
	Entries    []WALEntryView `json:"entries"`
	// NextBefore is the id to pass as before for the next, older page; empty
	// when this page is the last.
	NextBefore string `json:"next_before,omitempty"`
}

func (s *Server) registerWALTools() {
	if s.cfg.WAL == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "wal_append",
		Description: "Append an entry to a project's WAL, the state log the next session reads first. Write one after every finished lane, push, deploy, decision or abandoned path. Entries are append-only; a correction is a new entry. The time is the server's. " +
			"Say what you observed with [source: ...] (commit, test, URL), a decision with its why, negative results, open items with who does them. The owner does not read it: ask them with ask_owner. Pass session_id (your own) so the Stop hook finds your entry. " +
			"Example: {\"project_key\":\"HERO\",\"title\":\"HERO-12 import fixed\",\"kind\":\"RESULT\",\"body\":\"- result: 665 entries imported [source: make test]\",\"task_keys\":[\"HERO-12\"],\"commits\":[\"a1b2c3d4\"],\"session_id\":\"<your id>\"}.",
	}, s.walAppend)
	addTool(s.mcp, &mcp.Tool{
		Name: "wal_read",
		Description: "Read a project's WAL, newest entry first. Read the last 10 at the start of a session (the default). Filter by task_key, kind, query (text in title or body) or session_id; since is an RFC3339 time; next_before in the answer goes into before for the next, older page. " +
			"Example: {\"project_key\":\"HERO\",\"limit\":10} or {\"project_key\":\"HERO\",\"task_key\":\"HERO-12\",\"kind\":\"DECISION\"}.",
		Annotations: readOnly,
	}, s.walRead)
}

func (s *Server) walAppend(ctx context.Context, _ *mcp.CallToolRequest, in WALAppendIn) (*mcp.CallToolResult, WALAppendOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, tokenmodel.ScopeTasksWrite); err != nil {
		return nil, WALAppendOut{}, err
	}
	session := strings.TrimSpace(in.SessionID)
	if session == "" { // the token's actor id is "token#session" when the session is known
		_, session, _ = strings.Cut(actor.FromContext(ctx, tenant.Get(ctx)).ID, "#")
	}
	e, err := s.cfg.WAL.Append(ctx, &wal.AppendInput{
		ProjectKey: in.ProjectKey, Title: in.Title, Kind: in.Kind, Body: in.Body,
		TaskKeys: in.TaskKeys, Commits: in.Commits, Session: session, Author: actor.FromContext(ctx, tenant.Get(ctx)).Name,
	})
	if err != nil {
		return nil, WALAppendOut{}, err
	}
	out := WALAppendOut{Entry: walEntryView(e)}
	if ownerLine.MatchString(in.Body) {
		out.Warning = ownerLineWarning
	}
	return nil, out, nil
}

func (s *Server) walRead(ctx context.Context, _ *mcp.CallToolRequest, in WALReadIn) (*mcp.CallToolResult, WALReadOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, WALReadOut{}, err
	}
	r := &wal.ReadInput{
		ProjectKey: in.ProjectKey, Limit: in.Limit, TaskKey: in.TaskKey, Kind: in.Kind,
		Query: in.Query, Before: in.Before, Session: in.SessionID,
	}
	if strings.TrimSpace(in.Since) != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(in.Since))
		if err != nil {
			return nil, WALReadOut{}, errx.Validation("since must be an RFC3339 time, e.g. 2026-12-19T10:00:00Z")
		}
		r.Since = at
	}
	entries, err := s.cfg.WAL.Read(ctx, r)
	if err != nil {
		return nil, WALReadOut{}, err
	}
	out := WALReadOut{ProjectKey: strings.ToUpper(strings.TrimSpace(in.ProjectKey)), Entries: make([]WALEntryView, 0, len(entries))}
	for i := range entries {
		out.Entries = append(out.Entries, walEntryView(&entries[i]))
	}
	if n := len(entries); n > 0 && n >= walPageSize(in.Limit) {
		out.NextBefore = entries[n-1].ID.Hex()
	}
	return nil, out, nil
}

// walPageSize is the page size the service used for limit.
func walPageSize(limit int) int {
	switch {
	case limit <= 0:
		return wal.DefaultLimit
	case limit > wal.MaxLimit:
		return wal.MaxLimit
	}
	return limit
}

func walEntryView(e *model.Entry) WALEntryView {
	return WALEntryView{
		ID: e.ID.Hex(), At: e.CreatedAt.UTC().Format(time.RFC3339), Kind: string(e.Kind), Title: e.Title, Body: e.Body,
		TaskKeys: e.TaskKeys, Commits: e.Commits, SessionID: e.Session, Author: e.Author,
	}
}
