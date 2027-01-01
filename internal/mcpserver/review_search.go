package mcpserver

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/pkg/errx"
)

// searchIsOver refuses a hosted verdict that comes before the runner asked for it, which would
// end the search after the first find: only that message has the code, and the line about the
// passes that the verdict repeats. searched is false for everybody else, older runners included.
func (s *Server) searchIsOver(ctx context.Context, in *ReviewIn) (searched bool, err error) {
	tok := tokenhandlers.TokenFromContext(ctx)
	if s.hosted == nil || tok == nil || !tok.IsReviewer() || tok.ReviewID == "" {
		return false, nil
	}
	id, err := bson.ObjectIDFromHex(tok.RunID)
	if err != nil {
		return false, errRunScope("review without its run")
	}
	want, err := s.hosted.VerdictCode(ctx, id)
	if err != nil {
		return false, err
	}
	if want != "" && in.Code != want {
		return false, errx.Conflict("you were not asked for the verdict yet: end your turn with the list of your findings. The message that asks for the verdict has the verdict_code to pass here. Nothing was stored")
	}
	if want != "" && !slices.ContainsFunc(in.Checked, func(c string) bool { return strings.Contains(c, "Passes: ") }) {
		return false, errx.Validation(`"checked" has no line "Passes: …": copy it from the message that asked for the verdict. Nothing was stored`)
	}
	return want != "", nil
}
