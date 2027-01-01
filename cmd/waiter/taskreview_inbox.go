package main

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/thought"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/tenant"
)

// reviewInbox adds the task review digest to the tenant's inbox as a thought.
// The key goes in as a tag and is looked up first, so a repeated run of the
// job (a retry, a second worker) leaves one note a day.
type reviewInbox struct {
	thoughts thought.Service
	coll     *mongo.Collection
}

// Add puts text in the inbox of the tenant on ctx unless a note with key is there.
func (i *reviewInbox) Add(ctx context.Context, key, text string) error {
	n, err := i.coll.CountDocuments(ctx, bson.D{{Key: "tenantID", Value: tenant.Get(ctx)}, {Key: "tags", Value: key}})
	if err != nil {
		return fmt.Errorf("look for the digest note: %w", err)
	}
	if n > 0 {
		return nil
	}
	if _, err = i.thoughts.Create(ctx, &thought.CreateInput{Content: text, Source: thoughtmodel.SourceAPI, Tags: []string{thoughtmodel.TagNotice, "review-digest", key}}); err != nil {
		return fmt.Errorf("add the digest note: %w", err)
	}
	return nil
}
