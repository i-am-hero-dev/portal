//go:build integration

package storage_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names and limits that package page keeps in the database or does not export.
const (
	fieldPageID    = "pageID"
	fieldVersion   = "version"
	fieldSealedAt  = "sealedAt"
	fieldSealToken = "sealToken"

	staleSeal       = 10 * time.Minute
	stageKind       = "pages"
	auditValueRunes = 80
	maxReason       = 300
)

// bench is a service together with what it keeps: its database and bytes.
type bench struct {
	*page.Service
	ses   *mg.Session
	blobs page.Blobs
}

func (b *bench) coll() *mongo.Collection       { return b.ses.Collection("pages") }
func (b *bench) answerColl() *mongo.Collection { return b.ses.Collection("pageAnswers") }
func (b *bench) fieldColl() *mongo.Collection  { return b.ses.Collection("pageFields") }
func (b *bench) links() *mongo.Collection      { return b.ses.Collection("pageUploadLinks") }
func (b *bench) locks() *mongo.Collection      { return b.ses.Collection("pageLocks") }

func indexes(ses *mg.Session) error {
	return page.New(ses, page.NewMongoBlobs(ses.Collection("pageBlobs"))).EnsureIndexes(context.Background())
}

func testSession(t testing.TB) *mg.Session {
	t.Helper()
	return dockermongo.DatabaseWith(t, indexes)
}

func newSvc(t *testing.T) *bench {
	t.Helper()
	ses := testSession(t)
	blobs := page.NewMongoBlobs(ses.Collection("pageBlobs"))
	return &bench{Service: page.New(ses, blobs), ses: ses, blobs: blobs}
}

// use puts blobs in front of the store; settings made on the service before are lost.
func (b *bench) use(blobs page.Blobs) {
	b.blobs = blobs
	b.Service = page.New(b.ses, blobs)
}

// on is a second service on the same data that talks through ses.
func (b *bench) on(ses *mg.Session) *bench {
	return &bench{Service: page.New(ses, b.blobs), ses: b.ses, blobs: b.blobs}
}

// create publishes data through an upload link, on a task or, with a zero id,
// as a public page. It does not count against the cap of open public links.
func (b *bench) create(ctx context.Context, task bson.ObjectID, key, title string, data []byte) (*page.Page, error) {
	token, _, err := b.NewUploadLink(ctx, task, key, title)
	if err != nil {
		return nil, err
	}
	return b.CreateWithLink(context.Background(), token, "page.html", data)
}

func ctxFor(tid string) context.Context {
	return actor.Set(tenant.Set(context.Background(), tid), actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "bot"})
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

var slugShape = regexp.MustCompile(`^[0-9A-Za-z]{22}$`)

func validSlug(s string) bool { return slugShape.MatchString(s) }

// newSlug is a well-formed slug that no other page has.
func newSlug() string { return bson.NewObjectID().Hex()[2:] }

// setSeal marks the page as a replace does that sealed it at the given time.
func setSeal(t *testing.T, s *bench, p *page.Page, token bson.ObjectID, at time.Time) {
	t.Helper()
	_, err := s.coll().UpdateByID(context.Background(), p.ID,
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldSealedAt, Value: at}, {Key: fieldSealToken, Value: token}}}})
	require.NoError(t, err)
}

// expireLock makes the publishing lock of the tenant run out, as the lease of a slow holder does.
func expireLock(t *testing.T, s *bench, tid string) {
	t.Helper()
	res, err := s.locks().UpdateOne(context.Background(), bson.D{{Key: "tenantID", Value: tid}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "expiresAt", Value: utc.Now().Add(-time.Second)}}}})
	require.NoError(t, err)
	require.EqualValues(t, 1, res.MatchedCount, "a lock is held")
}
