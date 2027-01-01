package page

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Replacing a page in place: an agent that fixes a page it already published
// uploads the new file into the same page instead of publishing a second one.
// The page keeps its id and slug, so every link already sent out shows the new
// content after a reload; only the version goes up. Without this, each fix left
// another address behind that the owner had to find and delete by hand.

// Replace errors, written for the agent that reads them from curl or MCP.
var (
	ErrReplaceKind = errx.NotFound("page not found among this task's pages; a public page is replaced with public_page_upload_url and page_id")
	ErrReplaceOff  = errx.Validation("this page was switched off by the owner and cannot be replaced")
	ErrReplaceRace = errx.Conflict("the page changed while this upload ran; ask for a new link and upload again")
)

// NewReplaceLink creates a one-time link whose upload replaces the content of
// page p (the caller has loaded p for the current tenant and checked it is the
// page it means). An empty title keeps the page's title.
func (s *Service) NewReplaceLink(ctx context.Context, p *Page, title string) (token string, expires time.Time, err error) {
	if p.DisabledAt != nil {
		return "", time.Time{}, ErrReplaceOff
	}
	if err := p.roomForVersion(); err != nil {
		return "", time.Time{}, err
	}
	return s.newLink(ctx, &uploadLink{
		TaskID: p.TaskID, TaskKey: p.TaskKey, Title: cleanTitle(title, ""), PageID: p.ID,
	})
}

// replace stores data as the next version of the page the link names. The
// link's task must still be the page's task (a task link cannot replace a
// public page or another task's page). The new object is written under a new
// key first; the record is then switched to it only if nobody else replaced
// the page meanwhile. A task page keeps the old version (versions.go); of a
// public page the old object is deleted last.
func (s *Service) replace(ctx context.Context, l *uploadLink, data []byte) (*Page, error) {
	tid := tenant.MustGet(ctx)
	old, err := s.findOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: l.PageID}}))
	if err != nil {
		return nil, err
	}
	if old.TaskID != l.TaskID {
		return nil, ErrReplaceKind
	}
	if old.DisabledAt != nil {
		return nil, ErrReplaceOff
	}
	// The brake counts a replace like a new upload: replacing in a loop must
	// not be a way around the per-hour limit.
	if err := s.admit(ctx, tid); err != nil {
		return nil, err
	}
	next := *old
	sum := sha256.Sum256(data)
	next.Version = old.Version + 1
	next.Size, next.SHA256 = len(data), hex.EncodeToString(sum[:])
	// The key carries a unique suffix: two replaces racing for the same
	// version must not write the same object, or the loser's clean-up would
	// delete the bytes the winner's record points at.
	if l.Direct != nil {
		if l.Direct.Version != old.Version {
			if old.Version == l.Direct.Version+1 && old.StorageKey == stagedPageKey(l, old.Version, old.SHA256) {
				return old, nil
			}
			return nil, ErrReplaceRace
		}
		if err := old.roomForVersion(); err != nil {
			return nil, err
		}
		next.StorageKey = stagedPageKey(l, next.Version, next.SHA256)
	} else {
		if err := old.roomForVersion(); err != nil {
			return nil, err
		}
		next.StorageKey = fmt.Sprintf("pages/%s/%s/%d-%s.html", tid, old.ID.Hex(), next.Version, bson.NewObjectID().Hex())
	}
	// A replace without a title keeps the page's title; the file name only
	// ever names a new page.
	next.Title = cleanTitle(l.Title, old.Title)
	if err := s.blobs.Put(ctx, next.StorageKey, data); err != nil {
		return nil, err
	}
	if err := s.switchVersion(ctx, old, &next, data); err != nil {
		if l.Direct != nil {
			if current, readErr := s.Get(ctx, old.ID.Hex()); readErr == nil && current.StorageKey == next.StorageKey {
				return current, nil
			}
		}
		// The record still points at the old object, so the new one is an
		// orphan nobody can reach.
		s.dropBytes(ctx, next.StorageKey)
		return nil, err
	}
	// A reader that loaded the old record of a public page a moment ago may
	// miss the old object once; a reload fixes it.
	if !old.keepsVersions() {
		s.dropBytes(ctx, old.StorageKey)
	}
	s.tell(tid, old.TaskID)
	return &next, nil
}

// switchVersion checks the storage cap for the bytes added, carries the
// answers over and points the record at the new version, under the account's
// publishing lock like a new page (the cap check and the write must not
// interleave with another upload).
func (s *Service) switchVersion(ctx context.Context, old, next *Page, data []byte) error {
	_, unlock, err := s.lock(ctx, old.TenantID)
	if err != nil {
		return err
	}
	defer unlock()
	// Replaces serialize on the lock, so a version that moved since the
	// upload started means another replace won: stop before touching the
	// answers, which the winner has already carried to the same version.
	cur, err := s.findOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: old.ID}}))
	if err != nil {
		return err
	}
	if cur.Version != old.Version {
		return ErrReplaceRace
	}
	// Seal before the copy: from here no save on old.Version is
	// acknowledged, so the copy below cannot miss an acknowledged answer.
	token := bson.NewObjectID()
	version, ok, err := s.seal(ctx, old, token)
	if err != nil {
		return err
	}
	if !ok {
		return ErrReplaceRace
	}
	next.Version = version
	switched := false
	defer func() {
		if !switched {
			s.unseal(ctx, old, token)
		}
	}()
	grow := int64(next.Size)
	if old.keepsVersions() {
		next.Versions = old.AllVersions()
	} else {
		grow -= int64(old.Size)
	}
	if grow > 0 {
		if perr := s.checkPlan(ctx, grow); perr != nil {
			return perr
		}
	}
	if cerr := s.carryAnswers(ctx, old, next.Version, data, token); cerr != nil {
		return cerr
	}
	by := actor.FromContext(ctx, old.TenantID)
	now := utc.Now()
	res, err := s.coll.UpdateOne(ctx,
		mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: old.ID}, {Key: fieldVersion, Value: old.Version}, {Key: fieldSealToken, Value: token}}),
		bson.D{{Key: "$set", Value: bson.D{
			{Key: fieldVersion, Value: next.Version},
			{Key: "size", Value: next.Size},
			{Key: "sha256", Value: next.SHA256},
			{Key: "storageKey", Value: next.StorageKey},
			{Key: "title", Value: next.Title},
			{Key: "versions", Value: next.Versions},
			{Key: "updatedAt", Value: now},
			{Key: "updatedBy", Value: by},
		}}, {Key: "$unset", Value: bson.D{{Key: fieldSealedAt, Value: ""}, {Key: fieldSealToken, Value: ""}}}})
	if err != nil {
		s.dropAnswers(ctx, old.ID, next.Version, token)
		return fmt.Errorf("switch page version: %w", err)
	}
	if res.MatchedCount == 0 {
		s.dropAnswers(ctx, old.ID, next.Version, token)
		return ErrReplaceRace
	}
	switched = true
	next.UpdatedAt, next.UpdatedBy = &now, &by
	return nil
}
