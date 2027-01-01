package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// SetReviewSHA sets review.sha of a review comment that has none. The same one again
// is no error: two callers may write it at the same moment.
func (s *CommentMongoStorage) SetReviewSHA(ctx context.Context, id bson.ObjectID, sha string) error {
	if sha == "" {
		return errx.Validation("a review needs the commit it is about")
	}
	return s.setOnReview(ctx, id, "sha", sha, sha)
}

// SetReviewLate sets review.late of a review comment that has no sha.
func (s *CommentMongoStorage) SetReviewLate(ctx context.Context, id bson.ObjectID) error {
	return s.setOnReview(ctx, id, "late", true)
}

// SetReviewTakesBack sets review.takesBack of a review comment that has no sha.
func (s *CommentMongoStorage) SetReviewTakesBack(ctx context.Context, id bson.ObjectID, sha string) error {
	if sha == "" {
		return errx.Validation("a back that takes an ok back needs the commit of it")
	}
	return s.setOnReview(ctx, id, "takesBack", sha)
}

// SetReviewFollowUpTask records the task that has the follow-ups of a stored review and
// takes them off the list of those still to file, in one write.
func (s *CommentMongoStorage) SetReviewFollowUpTask(ctx context.Context, id bson.ObjectID, key string) error {
	return s.SetReviewFiled(ctx, id, key, "")
}

// SetReviewFiled is SetReviewFollowUpTask that also replaces the text of the comment, when
// body is not empty: a key that came after the text was written has to be named in it.
func (s *CommentMongoStorage) SetReviewFiled(ctx context.Context, id bson.ObjectID, key, body string) error {
	if key == "" {
		return s.dropUnfiled(ctx, id)
	}
	set := bson.M{"review.followUpTask": key, "review.followUps": filedDestinations(ctx, key)}
	if body != "" {
		set["body"] = bson.M{"$literal": body} // text, never a field path
	}
	res, err := s.coll.UpdateOne(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "review", Value: bson.D{{Key: "$type", Value: "object"}}}}),
		[]bson.M{{"$set": set}, {"$unset": bson.A{fieldUnfiled, "review.unfiledOf"}}})
	if err != nil {
		return fmt.Errorf("set the follow-up task of the review: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("no review under this id")
	}
	return nil
}

// setOnReview sets a field of a review that names no commit yet, or one of orSHA.
func (s *CommentMongoStorage) setOnReview(ctx context.Context, id bson.ObjectID, field string, value any, orSHA ...string) error {
	allowed := append(make(bson.A, 0, 1+len(orSHA)), nil) // null matches a review without the field
	for _, sha := range orSHA {
		allowed = append(allowed, sha)
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: id},
		{Key: "review", Value: bson.D{{Key: "$type", Value: "object"}}},
		{Key: "review.sha", Value: bson.D{{Key: "$in", Value: allowed}}},
	})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "review." + field, Value: value}}}})
	if err != nil {
		return fmt.Errorf("set %s of the review: %w", field, err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("no review without a commit under this id")
	}
	return nil
}

// SetNoSecondOpinion writes review.noSecondOpinion of an ok, both ways.
func (s *CommentMongoStorage) SetNoSecondOpinion(ctx context.Context, id bson.ObjectID, missing bool) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: "review.verdict", Value: model.ReviewOK}})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "review.noSecondOpinion", Value: missing}}}})
	if err != nil {
		return fmt.Errorf("set whether the ok is a second opinion: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("no ok under this id")
	}
	return nil
}

// Set the key in the same write that clears pending work. Preserve covered and settled points.
func filedDestinations(ctx context.Context, key string) bson.M {
	keep := bson.M{"$or": bson.A{
		bson.M{"$eq": bson.A{"$$p.severity", model.SeverityNit}},
		bson.M{"$ne": bson.A{bson.M{"$ifNull": bson.A{"$$p.destination", ""}}, ""}},
		bson.M{"$eq": bson.A{key, ""}},
	}}
	var dest any = key
	var branches bson.A
	for _, p := range model.FiledWork(ctx) {
		if p.Destination == "" || p.Destination == key {
			continue
		}
		same := bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{"$$p.what", bson.M{"$literal": p.What}}},
			bson.M{"$eq": bson.A{"$$p.where", bson.M{"$literal": p.Where}}},
		}}
		branches = append(branches, bson.M{"case": same, "then": p.Destination})
	}
	if len(branches) > 0 {
		dest = bson.M{"$switch": bson.M{"branches": branches, "default": key}}
	}
	filed := bson.M{"$mergeObjects": bson.A{"$$p", bson.M{"destination": dest}}}
	return bson.M{"$map": bson.M{"input": "$review.followUps", "as": "p", "in": bson.M{"$cond": bson.A{keep, "$$p", filed}}}}
}
