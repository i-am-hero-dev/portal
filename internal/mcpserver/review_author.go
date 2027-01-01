package mcpserver

import (
	"context"
	"slices"
	"strings"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// markReviewer notes on r whether iamhero knows which session gives the verdict,
// and refuses an ok of a session that did the work. ctx acts as the reviewer and
// unknown is why iamhero cannot tell who that is, both from asReviewer; key is
// the actor id of the connection. It returns why the verdict is of an unknown
// reviewer, "" when it is not. A token made for a person's scripts is a client
// like any other: an agent may hold it. sha is the commit under review, "" when
// the verdict is about none.
func (s *Server) markReviewer(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, key, unknown, sha string) (string, error) {
	who := actor.FromContext(ctx, tenant.Get(ctx))
	r.ReviewerUnknown = unknown != ""
	if !strings.Contains(who.ID, "#") {
		// A client that names nothing shares its id with every such client of the
		// token: that it is the author cannot be told.
		return unknown, nil
	}
	comments, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return "", err
	}
	same, err := s.sameSession(ctx)
	if err != nil {
		return "", err
	}
	authors := taskmodel.Authors(t, comments, same)
	if r.Verdict == taskmodel.ReviewOK && slices.ContainsFunc(authors, func(id string) bool { return same(id, who.ID) }) {
		return "", errx.Conflict("your session worked on " + t.Key + " (it claimed the task or handed it over), so its ok does not count as a review. Nothing was stored, and a review in progress goes on. " +
			"Put what your own reviewer found into report_progress; another session or the orchestrator posts the ok (Release card: " + s.releaseCardURL(t.ProjectID) + "). You may still post back." + whyOK(r))
	}
	if key != who.ID && slices.Contains(authors, key) {
		// The reviewer is known by its own word only, and that word was missing when
		// the work was done. An ok still counts when the hand-overs show that every
		// commit it accepts is the work of others. A back holds the release anyway,
		// and must not end the round: that would take the key off the authors.
		doubt := "this verdict is no ok"
		if r.Verdict == taskmodel.ReviewOK {
			if doubt, err = s.namelessWork(ctx, t, comments, sha, key, who.ID, same); err != nil || doubt == "" {
				return "", err
			}
		}
		unknown = "a session with your key worked on " + t.Key + " and did not say which one it was, so it may be yours: " + doubt + ". A session with another key, or the owner, has to accept it; an author that claims with its session_id avoids this"
		r.ReviewerUnknown = true
	}
	return unknown, nil
}

// whyOK explains to a reviewer who posted a back why it is refused as an ok.
func whyOK(r *taskmodel.Review) string {
	if !r.Turned() {
		return ""
	}
	return ". You posted a back: " + turnedNote + ". Without new_case on a point that has to be fixed it stays a back"
}

// namelessWork says why a commit that an ok at sha accepts may be the work of
// the session that named only its key, "" when the hand-overs rule that out.
func (s *Server) namelessWork(ctx context.Context, t *taskmodel.Task, comments []*taskmodel.Comment, sha, key, reviewer string, same func(a, b string) bool) (string, error) {
	if sha == "" {
		return "the review names no commit", nil
	}
	shas, doubt, err := s.acceptedBy(ctx, t, sha)
	if err != nil || doubt != "" {
		return doubt, err
	}
	if c := taskmodel.NotShownAsOthers(comments, shas, key, reviewer, same); c != "" {
		return "no hand-over shows that commit " + c[:8] + " is the work of another session", nil
	}
	return "", nil
}

// sameSession tells whether two actor ids are one session, by what the hooks
// reported until now.
func (s *Server) sameSession(ctx context.Context) (func(a, b string) bool, error) {
	var rows []eventmodel.SessionRow
	if s.cfg.Sessions != nil {
		var err error
		if rows, err = s.cfg.Sessions.ListSessions(ctx); err != nil {
			return nil, err
		}
	}
	return func(a, b string) bool { return sameSession(rows, a, b) }, nil
}

// sameSession reports whether two actor ids are one session: the same claude
// process, also after a new login, or two processes of a session that was
// resumed, as its hook reported them.
func sameSession(rows []eventmodel.SessionRow, a, b string) bool {
	if a == b || actor.Holds(a, b) || actor.Holds(b, a) {
		return true
	}
	if eventmodel.MCPCaller(a) != "" && eventmodel.MCPCaller(b) != "" {
		_, nameA, _ := strings.Cut(a, "#")
		_, nameB, _ := strings.Cut(b, "#")
		if nameA == nameB {
			return true
		}
	}
	return slices.ContainsFunc(rows, func(r eventmodel.SessionRow) bool { return r.Holds(a) && r.Holds(b) })
}
