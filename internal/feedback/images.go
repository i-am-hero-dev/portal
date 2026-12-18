package feedback

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// Screenshots on a report (HERO-134): a person pastes them into the web
// Feedback form. Kept in their own collection so listing reports stays
// light; the report holds only references.
const (
	MaxImages     = 3
	MaxImageBytes = 5 << 20
)

// ImageRef points at a stored screenshot.
type ImageRef struct {
	ID          bson.ObjectID `bson:"id"`
	ContentType string        `bson:"contentType"`
	Size        int           `bson:"size"`
}

type image struct {
	ID          bson.ObjectID `bson:"_id"`
	TenantID    string        `bson:"tenantID"`
	FeedbackID  bson.ObjectID `bson:"feedbackID"`
	ContentType string        `bson:"contentType"`
	Data        []byte        `bson:"data"`
}

// ErrImageNotFound: no such screenshot for this caller.
var ErrImageNotFound = errx.NotFound("screenshot not found")

func (s *Service) images() *mongo.Collection { return s.coll.Database().Collection("feedbackImages") }

// ensureImageIndexes: screenshots are fetched by id, listed by report.
func (s *Service) ensureImageIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.images(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "feedbackID", Value: 1}}},
	}); err != nil {
		return fmt.Errorf("feedback image indexes: %w", err)
	}
	return nil
}

// imageType sniffs data: only raster screenshots (PNG, JPEG, GIF, WebP) are
// kept; anything else (SVG, HTML, PDF) is refused, so a stored "image" can
// never be active content.
func imageType(data []byte) (string, bool) {
	ct := http.DetectContentType(data)
	switch ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return ct, true
	}
	return "", false
}

// AddImages stores screenshots for report it (of the caller's tenant) and
// records them on it. Checked before anything is written.
func (s *Service) AddImages(ctx context.Context, it *Item, files [][]byte) error {
	if len(files) > MaxImages {
		return errx.Validation(fmt.Sprintf("at most %d screenshots", MaxImages))
	}
	docs := make([]image, 0, len(files))
	for i, data := range files {
		if len(data) > MaxImageBytes {
			return errx.Validation(fmt.Sprintf("screenshot %d is over 5 MB", i+1))
		}
		ct, ok := imageType(data)
		if !ok {
			return errx.Validation(fmt.Sprintf("screenshot %d is not a PNG, JPEG, GIF or WebP image", i+1))
		}
		docs = append(docs, image{ID: bson.NewObjectID(), TenantID: it.TenantID, FeedbackID: it.ID, ContentType: ct, Data: data})
	}
	for _, d := range docs {
		if _, err := s.images().InsertOne(ctx, d); err != nil {
			return fmt.Errorf("store screenshot: %w", err)
		}
		it.Images = append(it.Images, ImageRef{ID: d.ID, ContentType: d.ContentType, Size: len(d.Data)})
	}
	if len(docs) == 0 {
		return nil
	}
	if _, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: it.ID}, {Key: "tenantID", Value: it.TenantID}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "images", Value: it.Images}}}}); err != nil {
		return fmt.Errorf("link screenshots: %w", err)
	}
	s.changed(it.TenantID) // the report on an open page gains its screenshots
	return nil
}

// Image returns a screenshot: from the caller's tenant, or any tenant's for
// a developer (who reads every account's reports).
func (s *Service) Image(ctx context.Context, id string, developer bool) (contentType string, data []byte, err error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return "", nil, ErrImageNotFound
	}
	filter := bson.D{{Key: "_id", Value: oid}}
	if !developer {
		filter = mg.MustWithTenant(ctx, filter)
	}
	var img image
	err = s.images().FindOne(ctx, filter, options.FindOne()).Decode(&img)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil, ErrImageNotFound
	}
	if err != nil {
		return "", nil, fmt.Errorf("find screenshot: %w", err)
	}
	return img.ContentType, img.Data, nil
}

// cleanPage keeps the page a report came from only when it is an app path
// ("/tasks/…"), never a full URL; it is shown as a link on the page.
func cleanPage(p string) string {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || len(p) > 500 || strings.ContainsAny(p, "\\\r\n") {
		return ""
	}
	return p
}
