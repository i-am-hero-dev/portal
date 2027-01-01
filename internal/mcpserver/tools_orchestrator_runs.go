// Package mcpserver — tools_orchestrator_runs.go: what the runs of a project's
// orchestrator did and cost, for the session that watches it.
package mcpserver

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/orchestrator"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const (
	defaultRunSpan = 24 * time.Hour
	defaultRuns    = 20
	maxRuns        = 100
	// maxRunCalls is how many calls of one run an answer has.
	maxRunCalls = 150
)

// OrchestratorRunsIn is the orchestrator_runs input.
type OrchestratorRunsIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	Since      string `json:"since,omitempty" jsonschema:"only runs that started at this time or later: RFC3339 or YYYY-MM-DD (midnight UTC); default the last 24 hours"`
	Before     string `json:"before,omitempty" jsonschema:"the next, older page: next_before of the last answer, as it is, with the same since. A time (RFC3339 or YYYY-MM-DD) gives the runs that started before it"`
	Limit      int    `json:"limit,omitempty" jsonschema:"1-100, default 20"`
	RunID      string `json:"run_id,omitempty" jsonschema:"one run, with every tool call it made in order; the other filters do not count then"`
	SkipCalls  int    `json:"skip_calls,omitempty" jsonschema:"with run_id: leave out this many calls from the start, to read on when the answer has more_calls"`
}

// OrchestratorToolCount is how often a run called a tool.
type OrchestratorToolCount struct {
	Tool   string `json:"tool"`
	Count  int    `json:"count"`
	Errors int    `json:"errors,omitempty"`
}

// OrchestratorRunError is a failure of a run: its own when Tool is empty, else a
// call that iamhero refused.
type OrchestratorRunError struct {
	Tool  string `json:"tool,omitempty"`
	Error string `json:"error"`
}

// OrchestratorRun is one run.
type OrchestratorRun struct {
	RunID string `json:"run_id"`
	// Session is the hosted session it was a turn of, the same for many runs.
	Session   string `json:"session"`
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at,omitempty"`
	State     string `json:"state"` // running, ended, failed, or unknown: the run is not stored any more
	// Replaced is why a new session took over, on the first run of the old one.
	Replaced string `json:"replaced,omitempty"`
	// Woke is what started it, one line for each kind of event with its tasks.
	Woke []string `json:"woke"`
	// CostUSD is left out when it is not known. AtLeast: a part has no price.
	CostUSD *float64 `json:"cost_usd,omitempty"`
	AtLeast bool     `json:"cost_at_least,omitempty"`
	Models  []string `json:"models"`
	// Tools counts the calls by tool; left out when there were none, they are not
	// read yet, or the run is from before they were counted: run_id has them.
	Tools  []OrchestratorToolCount `json:"tools,omitempty"`
	Errors []OrchestratorRunError  `json:"errors,omitempty"`
	// Reading: its calls are not read to the end yet. Incomplete: some of its
	// session is not stored, so it may have done more.
	Reading bool `json:"reading,omitempty"`
	// NoLog: the run is from before iamhero kept what woke it and what failed.
	NoLog      bool `json:"no_log,omitempty"`
	Incomplete bool `json:"incomplete,omitempty"`
}

// OrchestratorCall is one tool call of a run.
type OrchestratorCall struct {
	At       string `json:"at"`
	Tool     string `json:"tool"`
	Input    string `json:"input,omitempty"` // the beginning
	Error    string `json:"error,omitempty"`
	NoAnswer bool   `json:"no_answer,omitempty"`
}

// OrchestratorRunsOut lists runs, the newest first.
type OrchestratorRunsOut struct {
	Runs []OrchestratorRun `json:"runs"`
	// NextBefore goes into before for the older runs; empty when there are none.
	NextBefore string `json:"next_before,omitempty"`
	// Calls (with run_id) are the calls of the run, the oldest first; MoreCalls is
	// how many came after them.
	Calls     []OrchestratorCall `json:"calls,omitempty"`
	MoreCalls int                `json:"more_calls,omitempty"`
}

func (s *Server) registerOrchestratorRuns() {
	addTool(s.mcp, &mcp.Tool{
		Name: "orchestrator_runs", Annotations: readOnly,
		Description: "The runs of a project's own orchestrator since a time, newest first: start, end, state, the session it was a turn of, what woke it, cost in USD, models, tool calls by name with counts, errors. Default the last 24 hours. " +
			"With run_id: that run and its tool calls in order. Example: {\"project_key\":\"HERO\",\"since\":\"2026-12-24T10:00:00Z\"} or {\"project_key\":\"HERO\",\"run_id\":\"<id>\"}.",
	}, s.orchestratorRuns)
}

func (s *Server) orchestratorRuns(ctx context.Context, _ *mcp.CallToolRequest, in OrchestratorRunsIn) (*mcp.CallToolResult, OrchestratorRunsOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	none := OrchestratorRunsOut{}
	if err := requireOwnerTokenFor(ctx, "read the runs of the orchestrator"); err != nil {
		return nil, none, err
	}
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, none, err
	}
	p, err := s.projectByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, none, err
	}
	if in.RunID != "" {
		out, cerr := s.orchestratorCalls(ctx, p.ID, &in)
		return nil, out, cerr
	}
	since, before, err := runSpan(&in)
	if err != nil {
		return nil, none, err
	}
	page, older, err := s.orchestrators.RunsSince(ctx, p.ID, since, before, in.Limit)
	if err != nil {
		return nil, none, err
	}
	out := OrchestratorRunsOut{Runs: make([]OrchestratorRun, len(page))}
	for i := range page {
		out.Runs[i] = orchestratorRun(&page[i])
	}
	if older {
		out.NextBefore = orchestrator.AfterRun(&page[len(page)-1].Run).String()
	}
	return nil, out, nil
}

// runSpan checks the filters and fills in the ones that were left out.
func runSpan(in *OrchestratorRunsIn) (since time.Time, before orchestrator.RunCursor, err error) {
	if in.Limit == 0 {
		in.Limit = defaultRuns
	}
	if in.Limit < 1 || in.Limit > maxRuns {
		return since, before, errx.Validation("limit must be between 1 and 100")
	}
	if since, err = timeField("since", in.Since); err != nil {
		return since, before, err
	}
	if cursor, ok := orchestrator.ParseRunCursor(strings.TrimSpace(in.Before)); ok && !cursor.RunID.IsZero() {
		before = cursor
	} else if before.At, err = timeField("before", in.Before); err != nil {
		return since, before, errx.Validation("before must be next_before of the last answer, as it is, or a time")
	}
	if since.IsZero() {
		since = utc.Now().Add(-defaultRunSpan)
	}
	return since, before, nil
}

func (s *Server) orchestratorCalls(ctx context.Context, projectID bson.ObjectID, in *OrchestratorRunsIn) (OrchestratorRunsOut, error) {
	id, err := bson.ObjectIDFromHex(strings.TrimSpace(in.RunID))
	if err != nil {
		return OrchestratorRunsOut{}, orchestrator.ErrNoRun
	}
	if in.SkipCalls < 0 {
		return OrchestratorRunsOut{}, errx.Validation("skip_calls must be 0 or more")
	}
	run, calls, all, whole, err := s.orchestrators.RunCalls(ctx, projectID, id, in.SkipCalls, maxRunCalls)
	if err != nil {
		return OrchestratorRunsOut{}, err
	}
	v := orchestratorRun(run)
	v.Incomplete = !whole && !run.Live
	out := OrchestratorRunsOut{Runs: []OrchestratorRun{v}, Calls: []OrchestratorCall{}, MoreCalls: max(0, all-in.SkipCalls-len(calls))}
	for _, c := range calls {
		out.Calls = append(out.Calls, OrchestratorCall{At: c.At.Format(time.RFC3339), Tool: c.Tool, Input: c.Input, Error: c.Error, NoAnswer: c.NoAnswer})
	}
	return out, nil
}

func orchestratorRun(r *orchestrator.LoggedRun) OrchestratorRun {
	v := OrchestratorRun{RunID: r.RunID.Hex(), Session: r.Host().Hex(), StartedAt: r.At.UTC().Format(time.RFC3339), State: "ended", Woke: []string{}, Models: r.Models, AtLeast: r.Floor || r.Live}
	v.Replaced = r.Replaced
	if v.Models == nil {
		v.Models = []string{}
	}
	if !r.EndedAt.IsZero() {
		v.EndedAt = r.EndedAt.UTC().Format(time.RFC3339)
	}
	switch {
	case r.Gone:
		v.State = "unknown"
	case r.Live:
		v.State = "running"
	case r.Failed != "":
		v.State, v.Errors = "failed", []OrchestratorRunError{{Error: r.Failed}}
	}
	if !r.Gone && (r.USD > 0 || !v.AtLeast) {
		usd := math.Round(r.USD*10000) / 10000
		v.CostUSD = &usd
	}
	if v.NoLog = r.Log == nil || !r.Log.Kept; !v.NoLog {
		addLog(&v, r.Log)
	}
	return v
}

func addLog(v *OrchestratorRun, l *orchmodel.Log) {
	v.Reading, v.Incomplete = l.Open, l.Partial
	for _, c := range l.Causes() {
		line := c.What
		if len(c.Keys) > 0 {
			line += ": " + strings.Join(c.Keys, ", ")
		}
		v.Woke = append(v.Woke, line)
	}
	for _, t := range l.Tools {
		v.Tools = append(v.Tools, OrchestratorToolCount(t))
	}
	steps := slices.Concat(l.Steps, l.Refused)
	for i := range steps {
		if st := &steps[i]; st.Error != "" {
			v.Errors = append(v.Errors, OrchestratorRunError{Tool: st.Tool, Error: st.Error})
		}
	}
}
