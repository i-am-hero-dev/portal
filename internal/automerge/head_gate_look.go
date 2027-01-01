package automerge

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// unmarked reads verdicts and leaves them as they are, for a question that decides nothing.
type unmarked struct{ HeadVerdicts }

func (unmarked) SetNoSecondOpinion(context.Context, bson.ObjectID, bool) error { return nil }
