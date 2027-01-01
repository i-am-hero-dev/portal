package page

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// Takedown scopes. A page can be switched off on its own, or every page of an
// account at once; the second also stops the account from publishing more.
const (
	ScopePage    = "page"
	ScopeAccount = "account"
)

// ErrAccountDisabled is what an upload gets when the owner switched the
// account's pages off.
var ErrAccountDisabled = errx.Forbidden("publishing pages is switched off for this account; contact the owner of iamhero")

// maxReason bounds the owner's note on a takedown.
const maxReason = 300

// Takedown is one active switch-off, for the owner's list.
type Takedown struct {
	Scope string
	// Value is the slug of a page, or the tenant id of an account.
	Value  string
	Title  string // the page title, empty for an account
	Reason string
	At     time.Time
}

// accountTakedown is the stored switch-off of an account.
type accountTakedown struct {
	TenantID string    `bson:"tenantID"`
	Reason   string    `bson:"reason"`
	At       time.Time `bson:"at"`
}

func (s *Service) takedowns() *mongo.Collection {
	return s.coll.Database().Collection("pageTakedowns")
}

func (s *Service) ensureTakedownIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.takedowns(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("page takedown indexes: %w", err)
	}
	return nil
}

// accountOff reports whether the owner switched the account's pages off.
func (s *Service) accountOff(ctx context.Context, tenantID string) (bool, error) {
	err := s.takedowns().FindOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check page takedown: %w", err)
	}
	return true, nil
}

func cleanReason(r string) (string, error) {
	if len([]rune(r)) > maxReason {
		return "", errx.Validation("the reason is longer than 300 characters")
	}
	return r, nil
}

// The methods below are for the owner's admin page only. They read and write
// across accounts on purpose and carry no tenant filter: who may call them is
// decided by the admin gate, never here.

// DisablePage switches one page off: its address answers 404 at once. The
// record and the bytes stay, so the switch can be undone.
func (s *Service) DisablePage(ctx context.Context, slug, reason string) (*Page, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return nil, err
	}
	if !validSlug(slug) {
		return nil, ErrNotFound
	}
	var p Page
	err = s.coll.FindOneAndUpdate(ctx, bson.D{{Key: "slug", Value: slug}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "disabledAt", Value: utc.Now()}, {Key: fieldDisabledScope, Value: ScopePage}, {Key: "disabledReason", Value: reason}}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("disable page: %w", err)
	}
	s.tell(p.TenantID, p.TaskID)
	return &p, nil
}

// EnablePage undoes DisablePage.
func (s *Service) EnablePage(ctx context.Context, slug string) error {
	if !validSlug(slug) {
		return ErrNotFound
	}
	res, err := s.coll.UpdateOne(ctx, bson.D{{Key: "slug", Value: slug}, {Key: fieldDisabledScope, Value: ScopePage}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "disabledAt", Value: ""}, {Key: fieldDisabledScope, Value: ""}, {Key: "disabledReason", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("enable page: %w", err)
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// DisableAccount switches off every page of an account and stops it from
// publishing more. It returns how many existing pages went dark.
func (s *Service) DisableAccount(ctx context.Context, tenantID, reason string) (int64, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return 0, err
	}
	if tenantID == "" {
		return 0, errx.Validation("account id is required")
	}
	if _, err = s.takedowns().UpdateOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}},
		bson.D{{Key: "$set", Value: accountTakedown{TenantID: tenantID, Reason: reason, At: utc.Now()}}},
		options.UpdateOne().SetUpsert(true)); err != nil {
		return 0, fmt.Errorf("record page takedown: %w", err)
	}
	// Pages switched off one by one keep their own scope, so enabling the
	// account later does not bring them back.
	res, err := s.coll.UpdateMany(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "disabledAt", Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "disabledAt", Value: utc.Now()}, {Key: fieldDisabledScope, Value: ScopeAccount}, {Key: "disabledReason", Value: reason}}}})
	if err != nil {
		return 0, fmt.Errorf("disable account pages: %w", err)
	}
	return res.ModifiedCount, nil
}

// EnableAccount undoes DisableAccount and returns how many pages came back.
func (s *Service) EnableAccount(ctx context.Context, tenantID string) (int64, error) {
	if _, err := s.takedowns().DeleteOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}}); err != nil {
		return 0, fmt.Errorf("remove page takedown: %w", err)
	}
	res, err := s.coll.UpdateMany(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: fieldDisabledScope, Value: ScopeAccount}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "disabledAt", Value: ""}, {Key: fieldDisabledScope, Value: ""}, {Key: "disabledReason", Value: ""}}}})
	if err != nil {
		return 0, fmt.Errorf("enable account pages: %w", err)
	}
	return res.ModifiedCount, nil
}

// ListTakedowns lists what is switched off now: pages switched off on their own,
// then accounts, newest first.
func (s *Service) ListTakedowns(ctx context.Context) ([]Takedown, error) {
	pages, err := s.coll.Find(ctx, bson.D{{Key: fieldDisabledScope, Value: ScopePage}},
		options.Find().SetSort(bson.D{{Key: "disabledAt", Value: -1}}).SetLimit(200))
	if err != nil {
		return nil, fmt.Errorf("list disabled pages: %w", err)
	}
	var ps []Page
	if err = pages.All(ctx, &ps); err != nil {
		return nil, fmt.Errorf("decode disabled pages: %w", err)
	}
	out := make([]Takedown, 0, len(ps))
	for i := range ps {
		p := &ps[i]
		out = append(out, Takedown{Scope: ScopePage, Value: p.Slug, Title: p.Title, Reason: p.DisabledReason, At: *p.DisabledAt})
	}
	accts, err := s.takedowns().Find(ctx, bson.D{}, options.Find().SetSort(bson.D{{Key: "at", Value: -1}}).SetLimit(200))
	if err != nil {
		return nil, fmt.Errorf("list disabled accounts: %w", err)
	}
	var as []accountTakedown
	if err := accts.All(ctx, &as); err != nil {
		return nil, fmt.Errorf("decode disabled accounts: %w", err)
	}
	for _, a := range as {
		out = append(out, Takedown{Scope: ScopeAccount, Value: a.TenantID, Reason: a.Reason, At: a.At})
	}
	return out, nil
}
