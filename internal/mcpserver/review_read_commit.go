package mcpserver

import (
	"cmp"
	"context"
	"strings"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// readCommit refuses a verdict whose reviewer read another commit than the review asks for:
// it judges other work. read is what the reviewer says it read, "" when it did not say.
// asked is the commit of the review it answers, "" when that names none. must: a reviewer
// that does not say it is refused too, when the review is of a commit.
func readCommit(key, read, asked string, must bool) error {
	read = strings.ToLower(strings.TrimSpace(read))
	asked = strings.ToLower(asked)
	const stored = ". Nothing was stored"
	switch {
	case read == "" && must && asked != "":
		return errx.Validation("say in sha which commit you read: the 40 digits that git rev-parse HEAD prints in the folder of this review" + stored + ". It asks for " + asked + ": when you read another one, check that out and read it first. Then post the verdict again with sha")
	case read == "":
		return nil
	case !gitsha.Full(read):
		return errx.Validation("sha is the full id of the commit you read, 40 hex digits as git rev-parse HEAD prints it" + stored)
	case asked == "":
		return errx.Validation("your verdict answers no review of a commit that iamhero knows, so it cannot be about " + read[:8] + ": pass the review_id you were given, or leave sha out" + stored)
	case !strings.HasPrefix(read, asked): // an old record may have only the first digits
		return errx.Conflict("this review of " + key + " asks for the commit " + asked + ", and you read " + read + stored + ". Check out " + asked + ", read that, and post the verdict again")
	}
	return nil
}

// byHostedRun reports whether the call comes from a run that iamhero started to review.
func byHostedRun(ctx context.Context) bool {
	tok := tokenhandlers.TokenFromContext(ctx)
	return tok != nil && tok.IsReviewer()
}

// askedFor is the commit that the review was started for, also when it is over, "" when
// the verdict answers none that is known. sha is the commit of asked or of the review in
// progress. An asked one that is over and that the verdict does not name by its id may not
// be meant.
func askedFor(t *taskmodel.Task, asked *reaction.Request, sha, reviewID string) string {
	reviewID = strings.TrimSpace(reviewID)
	if asked != nil && !asked.Open && reviewID == "" {
		return ""
	}
	return cmp.Or(sha, t.StartedReviewSHA(reviewID))
}
