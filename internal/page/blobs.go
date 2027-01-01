package page

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// replaceUpsert makes Put create the object when it is new.
var replaceUpsert = options.Replace().SetUpsert(true)

// Blobs keeps the page bytes. R2 is used when it is configured (hub wiring);
// MongoBlobs is the fallback for development, so one code path serves both.
type Blobs interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// MongoBlobs keeps pages in a collection of their own. A page is at most
// 15 MB, under MongoDB's 16 MB document limit.
type MongoBlobs struct{ coll *mongo.Collection }

var _ Blobs = (*MongoBlobs)(nil)

// NewMongoBlobs uses coll (named "pageBlobs" by the wiring).
func NewMongoBlobs(coll *mongo.Collection) *MongoBlobs { return &MongoBlobs{coll: coll} }

type blobDoc struct {
	Key  string `bson:"_id"`
	Data []byte `bson:"data"`
}

// Put stores or replaces one object.
func (m *MongoBlobs) Put(ctx context.Context, key string, data []byte) error {
	_, err := m.coll.ReplaceOne(ctx, bson.D{{Key: "_id", Value: key}}, blobDoc{Key: key, Data: data},
		replaceUpsert)
	if err != nil {
		return fmt.Errorf("store page bytes: %w", err)
	}
	return nil
}

// Get reads one object.
func (m *MongoBlobs) Get(ctx context.Context, key string) ([]byte, error) {
	var d blobDoc
	err := m.coll.FindOne(ctx, bson.D{{Key: "_id", Value: key}}).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read page bytes: %w", err)
	}
	return d.Data, nil
}

// Delete removes one object; a missing one is not an error.
func (m *MongoBlobs) Delete(ctx context.Context, key string) error {
	if _, err := m.coll.DeleteOne(ctx, bson.D{{Key: "_id", Value: key}}); err != nil {
		return fmt.Errorf("delete page bytes: %w", err)
	}
	return nil
}

// R2Store is the part of the R2 client pages need (attachment.R2 satisfies
// it); declared here so this package does not import the attachment package.
type R2Store interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	GetUpTo(ctx context.Context, key string, limit int64) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// R2Blobs keeps pages in the attachments' R2 bucket under the "pages/"
// prefix. The object is stored as application/octet-stream, like HTML
// attachments: nothing in R2 is ever served to a browser as a page.
type R2Blobs struct{ r2 R2Store }

var _ Blobs = R2Blobs{}

// NewR2Blobs wraps an R2 client.
func NewR2Blobs(r2 R2Store) R2Blobs { return R2Blobs{r2: r2} }

// Put stores one object.
func (b R2Blobs) Put(ctx context.Context, key string, data []byte) error {
	return b.r2.Put(ctx, key, "application/octet-stream", data)
}

// Get reads one object, at most one byte over the page limit.
func (b R2Blobs) Get(ctx context.Context, key string) ([]byte, error) {
	return b.r2.GetUpTo(ctx, key, MaxSize+1)
}

// Delete removes one object.
func (b R2Blobs) Delete(ctx context.Context, key string) error { return b.r2.Delete(ctx, key) }
