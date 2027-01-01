package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// FindingKey uses the report itself. A proposed fix, severity and line number can change.
func (p ReviewPoint) FindingKey() string {
	normalize := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	path := p.Path
	if path == "" {
		path = pathOf(strings.TrimSpace(p.Where))
	}
	sum := sha256.Sum256([]byte(normalize(path) + "\x00" + normalize(p.What)))
	return hex.EncodeToString(sum[:])
}

// FindingRecord owns one current generation. Earlier reviews retain their own markers.
type FindingRecord struct {
	Key         string          `bson:"key"`
	Marker      string          `bson:"marker"`
	Destination string          `bson:"destination"`
	Reviews     []FindingReview `bson:"reviews"`
}

type FindingReview struct {
	Source  bson.ObjectID `bson:"source"`
	Verdict string        `bson:"verdict"`
	Marker  string        `bson:"marker"`
}

// FindingWrite replaces only the generation read, or inserts when Previous is empty.
type FindingWrite struct {
	Key, Previous, Destination string
	Review                     FindingReview
}

type filingID struct{}
type filedWork struct{}

// WithFilingID allocates the comment id before filing a synchronous verdict.
func WithFilingID(ctx context.Context) context.Context {
	if !FilingID(ctx).IsZero() {
		return ctx
	}
	return context.WithValue(ctx, filingID{}, bson.NewObjectID())
}
func FilingID(ctx context.Context) bson.ObjectID {
	id, _ := ctx.Value(filingID{}).(bson.ObjectID)
	return id
}

// WithFiledWork carries the distinct destinations into the atomic comment update.
func WithFiledWork(ctx context.Context, work []ReviewPoint) context.Context {
	return context.WithValue(ctx, filedWork{}, work)
}

func FiledWork(ctx context.Context) []ReviewPoint {
	work, _ := ctx.Value(filedWork{}).([]ReviewPoint)
	return work
}

// ApplyFiled maps results to the original points, leaving nits and prior links intact.
func (r *Review) ApplyFiled(work []ReviewPoint) {
	r.FollowUps = slices.Clone(r.FollowUps)
	for i, p := range r.FollowUps {
		if p.Destination != "" || p.Severity == SeverityNit {
			continue
		}
		for _, q := range work {
			if q.Destination != "" && q.Where == p.Where && q.What == p.What {
				r.FollowUps[i].Destination = q.Destination
				r.FollowUps[i].Reused = q.Reused
				break
			}
		}
	}
}

// WithReviewFiling keeps the same comment identity if writing the verdict fails.
func WithReviewFiling(ctx context.Context, id bson.ObjectID) context.Context {
	return context.WithValue(ctx, filingID{}, id)
}
