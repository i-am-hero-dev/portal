package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"
	"golang.org/x/sync/errgroup"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ agentevent.SessionBoard = (*SessionBoard)(nil)

// SessionBoard puts the Sessions page together. Every source but List is
// optional: without it the rows lack that part.
type SessionBoard struct {
	List  agentevent.SessionList
	Store agentevent.BoardStorage
	Roles agentevent.SessionRoles
	// Keys names the projects of Roles; a role of one without a key is left out.
	Keys  agentevent.ProjectKeys
	Runs  agentevent.HostedRuns
	Calls agentevent.HostedCalls
}

// Board reads the page with a fixed number of queries, however many sessions. What
// does not depend on each other is read at the same time.
func (b *SessionBoard) Board(ctx context.Context, project string) (*agentevent.Board, error) {
	out := &agentevent.Board{Now: utc.Now()}
	var roles model.Roles
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		rows, err := b.List.ListSessions(gctx)
		if err != nil {
			return err
		}
		out.Rows, err = b.withStrips(gctx, rows)
		return err
	})
	g.Go(func() (err error) {
		roles, err = b.roles(gctx)
		return err
	})
	if b.Runs != nil {
		g.Go(func() (err error) {
			out.Runs, err = b.Runs.RecentHosted(gctx, project, out.Now.Add(-model.PausedWindow), out.Now.Add(-agentevent.HostedWindow), agentevent.MaxHosted)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	for i := range out.Rows {
		out.Rows[i].Roles = roles[out.Rows[i].SessionID]
	}
	if project != "" {
		out.Rows = slices.DeleteFunc(out.Rows, func(r model.BoardRow) bool { return !r.InProject(project) })
	}
	return out, nil
}

// roles reads what each session is used for, with the keys of the projects, in
// the order of the keys.
func (b *SessionBoard) roles(ctx context.Context) (model.Roles, error) {
	if b.Roles == nil || b.Keys == nil {
		return nil, nil
	}
	var roles model.Roles
	var keys map[bson.ObjectID]string
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { roles, err = b.Roles.SessionRoles(gctx); return err })
	g.Go(func() (err error) { keys, err = b.Keys.ProjectKeys(gctx); return err })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	for id, in := range roles {
		for i := range in {
			in[i].Key = keys[in[i].ProjectID]
		}
		in = slices.DeleteFunc(in, func(r model.ProjectRole) bool { return r.Key == "" })
		slices.SortFunc(in, func(a, b model.ProjectRole) int { return strings.Compare(a.Key, b.Key) })
		roles[id] = in
	}
	return roles, nil
}

func (b *SessionBoard) withStrips(ctx context.Context, rows []model.SessionRow) ([]model.BoardRow, error) {
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].SessionID
	}
	var strips map[string]model.ActivityStrip
	if b.Store != nil {
		var err error
		if strips, err = b.Store.ActivityOf(ctx, ids, utc.Now()); err != nil {
			return nil, err
		}
	}
	out := make([]model.BoardRow, len(rows))
	for i := range rows {
		out[i] = model.BoardRow{SessionRow: rows[i], Strip: strips[ids[i]]}
	}
	return out, nil
}

// Session implements agentevent.SessionBoard. All it reads needs only the id, so it
// is read at the same time.
func (b *SessionBoard) Session(ctx context.Context, sessionID string) (*model.BoardRow, []model.Activity, error) {
	var row model.BoardRow
	var roles model.Roles
	var strips map[string]model.ActivityStrip
	var log []model.Activity
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		s, err := b.List.GetSession(gctx, sessionID)
		if errors.Is(err, agentevent.ErrSessionNotFound) {
			return errx.NotFound("session not found")
		}
		if err == nil {
			row.SessionRow = *s
		}
		return err
	})
	g.Go(func() (err error) { roles, err = b.roles(gctx); return err })
	if b.Store != nil {
		g.Go(func() (err error) {
			strips, err = b.Store.ActivityOf(gctx, []string{sessionID}, utc.Now())
			return err
		})
		g.Go(func() error {
			events, err := b.Store.SessionEvents(gctx, sessionID, agentevent.SessionLogLines)
			if err != nil {
				return err
			}
			log = make([]model.Activity, len(events))
			for i := range events {
				log[i] = model.Summarize(&events[i])
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	row.Strip, row.Roles = strips[sessionID], roles[sessionID]
	return &row, log, nil
}

// HostedRun implements agentevent.SessionBoard. A run of another member is not
// found: what an agent called is only for the person whose computer hosts it. The
// calls are read at the same time as the run and dropped then.
func (b *SessionBoard) HostedRun(ctx context.Context, id bson.ObjectID) (*runnermodel.Run, []model.Activity, error) {
	notFound := errx.NotFound("hosted run not found")
	if b.Runs == nil || b.Calls == nil {
		return nil, nil, notFound
	}
	var run *runnermodel.Run
	var calls []runnermodel.SessionEvent
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		if run, err = b.Runs.Get(gctx, tenant.MustGet(gctx), id); err == nil && (run.Owner() != mg.OwnerOf(gctx) || !run.KeeperSession) {
			err = notFound
		}
		return err
	})
	g.Go(func() (err error) {
		calls, err = b.Calls.RecentCalls(gctx, id, agentevent.SessionLogLines)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	return run, hostedLog(calls), nil
}

// hostedLog turns the calls of a hosted agent, the newest first, into the lines
// a hook event gives: the same few fields of the input, never an answer.
func hostedLog(events []runnermodel.SessionEvent) []model.Activity {
	failed := map[string]bool{}
	var out []model.Activity
	for i := range events {
		var e agent.Event
		if events[i].Truncated || json.Unmarshal([]byte(events[i].Payload), &e) != nil || e.Tool == nil {
			continue
		}
		if e.Kind == agent.EventToolResult { // it comes before its call here
			failed[e.Tool.ID] = e.Tool.IsError
			continue
		}
		var input map[string]any
		_ = json.Unmarshal(e.Tool.Input, &input) //nolint:errcheck // no summary then
		out = append(out, model.Summarize(&model.Event{
			ReceivedAt: e.Time, HookEvent: model.HookPostToolUse, ToolName: e.Tool.Name, Failed: failed[e.Tool.ID],
			Payload: bson.M{"tool_input": input},
		}))
	}
	return out
}
