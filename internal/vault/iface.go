package vault

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Storage is what Service needs from Store; an interface so service tests run on a mock.
type Storage interface {
	Insert(ctx context.Context, v *Vault) error
	ByName(ctx context.Context, name string) (*Vault, error)
	List(ctx context.Context) ([]*Vault, error)
	SetEnrollCode(ctx context.Context, id bson.ObjectID, hash string, exp time.Time) error
	SetDisabled(ctx context.Context, id bson.ObjectID, disabled bool) error
	Enroll(ctx context.Context, codeHash, tokenHash string, now time.Time) (*Vault, error)
	ByToken(ctx context.Context, tokenHash string) (*Vault, error)
	SaveBeat(ctx context.Context, id bson.ObjectID, baseURL string, hb Heartbeat) error
}

var _ Storage = (*Store)(nil)
