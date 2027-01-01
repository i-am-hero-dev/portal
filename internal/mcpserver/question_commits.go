package mcpserver

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/errx"
)

// why says what to do about a commit that the owner need not decide.
func why(c *release.Standing) string {
	sha := c.Commit.ShortSHA()
	switch {
	case c.Hold != nil:
		return sha + " is on hold, which an approval does not end: do what its reason says; the owner clears it on the Release card (card_url of release_candidate)"
	case c.Ready():
		return "nothing holds " + sha + " itself, so it needs no approval"
	case c.Block.Reason == release.ReasonNoTask:
		return "the owner is not asked about " + sha + ", which names no task: start_review it on an open task of the project, message a Codex session to review it, and its ok there lets it ship. If no Codex session can be had, the owner approves it on the Release card (card_url of release_candidate)"
	}
	return "the owner is not asked about " + sha + ", which only lacks an ok: get a review of it by another model"
}

// commitsToApprove finds the full shas of the commits a question asks to approve.
// One that a review can clear is refused: the owner is not a reviewer.
func (s *Server) commitsToApprove(ctx context.Context, projectID bson.ObjectID, shas []string) ([]string, error) {
	if len(shas) == 0 {
		return nil, nil
	}
	if s.releases == nil {
		return nil, errx.Validation("this server does not know the releases: ask without commits")
	}
	st, err := s.releases.Candidate(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, sha := range shas {
		at := -1
		if st.Line != nil {
			at = st.Line.Find(strings.TrimSpace(sha))
		}
		if at < 0 {
			return nil, errx.Validation("commits: no single commit after production of this project starts with " + sha + "; see release_candidate. Nothing was stored")
		}
		full := st.Line.Commits[at].SHA
		if where := st.Standing(full); where != nil && (where.Reviewable() || where.Ready() || where.Hold != nil) {
			return nil, errx.Validation("commits: " + why(where) + ". Nothing was stored")
		}
		if !slices.Contains(out, full) {
			out = append(out, full)
		}
	}
	return out, nil
}
